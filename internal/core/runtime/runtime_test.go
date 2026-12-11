package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/llm"
	"github.com/zhimoe/goru/internal/protocol"
)

type scriptProvider struct {
	step int
}

func (s *scriptProvider) Name() string { return "mock" }

func (s *scriptProvider) Stream(_ context.Context, _ llm.Request, onDelta func(llm.Delta)) (llm.Response, error) {
	s.step++
	switch s.step {
	case 1:
		return llm.Response{
			ToolCalls: []protocol.ToolCall{{
				ID:        "tc1",
				Name:      "write_file",
				Arguments: map[string]any{"path": "hello.txt", "content": "v1"},
			}},
			Usage: protocol.Usage{InputTokens: 10, OutputTokens: 5},
		}, nil
	default:
		if onDelta != nil {
			onDelta(llm.Delta{Text: "Created hello.txt"})
		}
		return llm.Response{
			Text:       "Created hello.txt",
			StopReason: "end_turn",
			Usage:      protocol.Usage{InputTokens: 20, OutputTokens: 8},
		}, nil
	}
}

func TestRuntimeTurnAuditAndRewind(t *testing.T) {
	ws := t.TempDir()
	rt, err := New(t.Context(), Options{
		Workspace:      ws,
		InMemoryStore:  true,
		ApprovalMode:   "full-auto",
		DisableMCP:     true,
		CustomProvider: &scriptProvider{},
	})
	if err != nil {
		t.Fatalf("runtime.New: %v", err)
	}
	defer rt.Close()

	var events []protocol.Event
	trace, err := rt.RunTurn(t.Context(), engine.TurnInput{
		SessionID: "s1",
		Prompt:    "create hello.txt",
	}, func(ev protocol.Event) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if trace.Steps != 2 || len(trace.Tools) != 1 || trace.Tools[0].ToolName != "write_file" {
		t.Fatalf("unexpected trace: %+v", trace)
	}
	if trace.StopReason != "end_turn" || trace.Error != "" || trace.Tools[0].Status != "ok" {
		t.Fatalf("unexpected trace outcome: stop=%q err=%q toolStatus=%q", trace.StopReason, trace.Error, trace.Tools[0].Status)
	}
	data, err := os.ReadFile(filepath.Join(ws, "hello.txt"))
	if err != nil || string(data) != "v1" {
		t.Fatalf("expected hello.txt=v1, got %q err=%v", string(data), err)
	}

	// Verify audit trail recorded for s1 write_file with allow/ok decision.
	audits, err := rt.Store.ListAudit(t.Context(), "s1", 20)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	var sawWriteAudit bool
	for _, a := range audits {
		if a.SessionID == "s1" && a.Action == "write_file" && (a.Outcome == "allow" || a.Outcome == "ok") {
			sawWriteAudit = true
			break
		}
	}
	if !sawWriteAudit {
		t.Fatalf("expected audit event for session=s1 action=write_file outcome=allow|ok, got %+v", audits)
	}

	// Verify rewind restores workspace by deleting hello.txt back to user message.
	msgs, err := rt.Store.ListBranch(t.Context(), "s1", "")
	if err != nil {
		t.Fatalf("ListBranch: %v", err)
	}
	if len(msgs) < 2 {
		t.Fatalf("expected >= 2 messages, got %d", len(msgs))
	}
	restored, err := rt.Engine.Rewind(t.Context(), "s1", msgs[0].ID)
	if err != nil || restored != 1 {
		t.Fatalf("Rewind: restored=%d err=%v", restored, err)
	}
	if _, err := os.Stat(filepath.Join(ws, "hello.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected hello.txt removed after rewind")
	}
}
