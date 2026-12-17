package web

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

	"request-audit/internal/capture"
	"request-audit/internal/store"
)

func TestPluginReportAndReplayThroughRecorder(t *testing.T) {
	var gotAuth, gotQuery, gotReplayHeader, gotBody string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotQuery = r.URL.RawQuery
		gotReplayHeader = r.Header.Get("X-Request-Audit-Replay-Of")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.Header().Set("X-Oneapi-Request-Id", "new-replay-request-id")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"ok\":true}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	upstreamURL, _ := url.Parse(upstream.URL)

	st, err := store.New(t.TempDir(), bytes.Repeat([]byte{0x31}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	proxy, err := capture.New(capture.Config{Upstream: upstreamURL, Store: st, MaxBodyBytes: 1 << 20, MaxActiveCaptures: 2})
	if err != nil {
		t.Fatal(err)
	}
	proxyServer := httptest.NewServer(proxy)
	defer proxyServer.Close()

	original := `{"model":"original-model","messages":[{"role":"user","content":"original"}],"stream":true}`
	originalID := "abcdef0123456789abcdef0123456789"
	payload := store.Payload{}
	payload.Trace.RequestURI = "/v1/chat/completions?key=old-query-secret&temperature=0.1"
	payload.Trace.RequestHeaders = map[string][]string{"Authorization": {"Bearer old-credential"}, "Content-Type": {"application/json"}, "Accept": {"text/event-stream"}}
	payload.Trace.RequestBody = []byte(original)
	idx := store.Index{ID: originalID, RequestID: "original-request-id", StartedAt: time.Now().UTC(), Method: "POST", Path: "/v1/chat/completions?temperature=0.1", Model: "original-model", Status: 200}
	if err := st.SaveTrace(idx, payload); err != nil {
		t.Fatal(err)
	}

	adminToken, pluginToken := "admin-secret-token-for-tests-0001", "plugin-secret-token-for-tests-0002"
	ui := New(Config{Store: st, AdminToken: adminToken, PluginToken: pluginToken, ReplayProxyURL: proxyServer.URL})

	pluginBody := `{"context":{"model":"original-model"},"record":{"requestId":"original-request-id","durationMs":321,"cost":{"quota":12}}}`
	pluginReq := httptest.NewRequest(http.MethodPost, "/api/plugin/report", strings.NewReader(pluginBody))
	pluginReq.Header.Set("Authorization", "Bearer "+pluginToken)
	pluginReq.Header.Set("Content-Type", "application/json")
	pluginRec := httptest.NewRecorder()
	ui.ServeHTTP(pluginRec, pluginReq)
	if pluginRec.Code != http.StatusAccepted {
		t.Fatalf("plugin report status %d: %s", pluginRec.Code, pluginRec.Body.String())
	}

	replayBody := `{"header_name":"Authorization","header_value":"Bearer fresh-credential","body":null}`
	replayReq := httptest.NewRequest(http.MethodPost, "/api/traces/"+originalID+"/replay", strings.NewReader(replayBody))
	replayReq.Header.Set("Authorization", "Bearer "+adminToken)
	replayReq.Header.Set("Content-Type", "application/json")
	replayRec := httptest.NewRecorder()
	ui.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusOK {
		t.Fatalf("replay status %d: %s", replayRec.Code, replayRec.Body.String())
	}
	if !strings.Contains(replayRec.Body.String(), "[DONE]") {
		t.Fatalf("SSE response not streamed back: %s", replayRec.Body.String())
	}
	if gotAuth != "Bearer fresh-credential" {
		t.Fatalf("old credential was reused or new credential missing: %q", gotAuth)
	}
	if strings.Contains(gotQuery, "key=") {
		t.Fatalf("old query credential leaked into replay: %s", gotQuery)
	}
	if gotReplayHeader != "" {
		t.Fatalf("internal replay marker leaked to New API: %s", gotReplayHeader)
	}
	if gotBody != original {
		t.Fatalf("original request body mismatch: %s", gotBody)
	}

	// The asynchronous plugin report and the transparent trace are linked by request ID.
	report, err := st.GetReport("original-request-id")
	if err != nil || report == nil {
		t.Fatalf("plugin report was not saved: %v", err)
	}
	var record map[string]any
	if err := json.Unmarshal(report.Record, &record); err != nil {
		t.Fatal(err)
	}
	if record["requestId"] != "original-request-id" {
		t.Fatal("report request ID mismatch")
	}

	var replayTrace *store.Index
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		for _, candidate := range st.List(20, "", 0) {
			if candidate.ReplayOfID == originalID {
				copy := candidate
				replayTrace = &copy
				break
			}
		}
		if replayTrace != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if replayTrace == nil {
		t.Fatal("resubmitted request was not captured as a new trace")
	}
}
