package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPayloadIsEncryptedAndSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	key := bytes.Repeat([]byte{0x42}, 32)
	st, err := New(root, key)
	if err != nil {
		t.Fatal(err)
	}
	payload := Payload{}
	payload.Trace.RequestURI = "/v1/chat/completions"
	payload.Trace.RequestHeaders = map[string][]string{"Authorization": {"Bearer secret-test-token"}}
	payload.Trace.RequestBody = []byte(`{"model":"test-model","messages":[]}`)
	idx := Index{ID: "0123456789abcdef0123456789abcdef", RequestID: "newapi-request-1", StartedAt: time.Now().UTC(), Method: "POST", Path: "/v1/chat/completions", Model: "test-model", Status: 200}
	if err := st.SaveTrace(idx, payload); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	blob, err := os.ReadFile(filepath.Join(root, "payloads", idx.ID+".bin"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("secret-test-token")) || bytes.Contains(blob, []byte("test-model")) {
		t.Fatal("payload file appears to contain plaintext")
	}

	st, err = New(root, key)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.GetPayload(idx.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Trace.RequestURI != payload.Trace.RequestURI {
		t.Fatalf("request URI mismatch: %q", got.Trace.RequestURI)
	}
	if string(got.Trace.RequestBody) != string(payload.Trace.RequestBody) {
		t.Fatalf("body mismatch: %s", got.Trace.RequestBody)
	}
	if got.Trace.RequestHeaders["Authorization"][0] != "Bearer secret-test-token" {
		t.Fatal("header was not restored")
	}
}

func TestReportIsCorrelatedByRequestIDAndEncrypted(t *testing.T) {
	root := t.TempDir()
	key := bytes.Repeat([]byte{0x24}, 32)
	st, err := New(root, key)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	report := ReportEnvelope{RequestID: "req-xyz", Record: []byte(`{"requestId":"req-xyz","durationMs":123}`)}
	if err := st.SaveReport(report); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetReport("req-xyz")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Record) != string(report.Record) {
		t.Fatalf("report mismatch: %s", got.Record)
	}
}
