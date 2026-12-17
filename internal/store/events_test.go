package store

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestPluginEventEncryptedRoundTripAndList(t *testing.T) {
	st, err := New(t.TempDir(),bytes.Repeat([]byte{0x42},32)); if err != nil { t.Fatal(err) }; defer st.Close()
	input := PluginEvent{
		Type:"report", RequestID:"req-123", Model:"gpt-test", Path:"/v1/chat/completions",
		ReceivedAt:time.Now().UTC(), Context:json.RawMessage(`{"model":"gpt-test"}`),
		Data:json.RawMessage(`{"requestId":"req-123","request":{"body":{"model":"gpt-test"}}}`),
	}
	saved, err := st.SavePluginEvent(input); if err != nil { t.Fatal(err) }
	if saved.ID == "" { t.Fatal("event ID was not generated") }
	loaded, err := st.GetPluginEvent(saved.ID); if err != nil { t.Fatal(err) }
	if loaded.RequestID != input.RequestID || string(loaded.Data) != string(input.Data) { t.Fatalf("round trip mismatch: %#v",loaded) }
	items, err := st.ListPluginEvents(20,"report","gpt-test"); if err != nil { t.Fatal(err) }
	if len(items)!=1 || items[0].ID!=saved.ID { t.Fatalf("unexpected list result: %#v",items) }
	if len(items[0].Data)!=0 || len(items[0].Context)!=0 { t.Fatal("list response should omit private event payload") }
}
