package capture

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"request-audit/internal/store"
)

func TestProxyCapturesRawHTTPAndSSEAndSanitizesIndexURI(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !bytes.Contains(body, []byte(`"model":"test-model"`)) {
			t.Errorf("upstream did not receive original body: %s", body)
		}
		w.Header().Set("X-Oneapi-Request-Id", "oneapi-req-123")
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"id\":\"x\"}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.New(t.TempDir(), bytes.Repeat([]byte{0x11}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	proxy, err := New(Config{Upstream: target, Store: st, MaxBodyBytes: 1 << 20, MaxActiveCaptures: 2})
	if err != nil {
		t.Fatal(err)
	}
	proxyServer := httptest.NewServer(proxy)
	defer proxyServer.Close()
	body := `{"model":"test-model","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	req, err := http.NewRequest(http.MethodPost, proxyServer.URL+"/v1/chat/completions?key=plaintext-url-secret&temperature=0.2", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer raw-header-secret")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	gotBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !bytes.Contains(gotBody, []byte("[DONE]")) {
		t.Fatalf("SSE was not transparently forwarded: %s", gotBody)
	}
	if resp.Header.Get("X-Oneapi-Request-Id") != "oneapi-req-123" {
		t.Fatal("request id response header was not forwarded")
	}

	var items []store.Index
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		items = st.List(10, "", 0)
		if len(items) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(items) != 1 {
		t.Fatalf("expected one trace, got %d", len(items))
	}
	idx := items[0]
	if idx.RequestID != "oneapi-req-123" {
		t.Fatalf("request id mismatch: %s", idx.RequestID)
	}
	if !idx.Stream {
		t.Fatal("SSE response not detected")
	}
	if strings.Contains(idx.Path, "plaintext-url-secret") {
		t.Fatalf("query credential leaked into plaintext index: %s", idx.Path)
	}
	payload, err := st.GetPayload(idx.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(payload.Trace.RequestBody, []byte(body)) {
		t.Fatalf("raw request body mismatch: %s", payload.Trace.RequestBody)
	}
	if !bytes.Contains(payload.Trace.ResponseBody, []byte("[DONE]")) {
		t.Fatalf("raw SSE body missing: %s", payload.Trace.ResponseBody)
	}
	if !strings.Contains(payload.Trace.RequestURI, "plaintext-url-secret") {
		t.Fatal("full URL query was not kept in encrypted payload")
	}
	if payload.Trace.RequestHeaders["Authorization"][0] != "Bearer raw-header-secret" {
		t.Fatal("original request header not captured")
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload.Trace.RequestBody, &decoded); err != nil {
		t.Fatal(err)
	}
}
