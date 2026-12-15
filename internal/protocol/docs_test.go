package protocol

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocumentedTextDelta(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.ReplaceAll(string(data), "\r\n", "\n")
	_, example, ok := strings.Cut(doc, "```json\n")
	raw, _, closed := strings.Cut(example, "\n```")
	if !ok || !closed {
		t.Fatal("missing event example")
	}
	var ev Event
	if err := json.Unmarshal([]byte(raw), &ev, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	if ev.Type != EventTextDelta || ev.Seq < 1 || ev.ID == "" || ev.SessionID == "" || ev.TurnID == "" || ev.Timestamp.IsZero() || ev.Payload["text"] == "" || ev.Payload["text"] == nil {
		t.Fatalf("invalid documented event: %+v", ev)
	}
}
