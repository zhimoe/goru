package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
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

type blockingProvider struct {
	entered chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (b *blockingProvider) Name() string { return "blocking" }
func (b *blockingProvider) Stream(ctx context.Context, _ llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	if b.calls.Add(1) == 1 {
		close(b.entered)
		select {
		case <-ctx.Done():
			return llm.Response{}, ctx.Err()
		case <-b.release:
		}
	}
	return llm.Response{Text: "ok", StopReason: "end_turn"}, nil
}

func TestSameSessionMutualExclusion(t *testing.T) {
	prov := &blockingProvider{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	rt, err := New(t.Context(), Options{
		Workspace:      t.TempDir(),
		InMemoryStore:  true,
		ApprovalMode:   "full-auto",
		DisableMCP:     true,
		CustomProvider: prov,
	})
	if err != nil {
		t.Fatalf("runtime.New: %v", err)
	}
	defer rt.Close()

	var wg sync.WaitGroup
	var err1 error
	wg.Go(func() {
		_, err1 = rt.RunTurn(t.Context(), engine.TurnInput{
			SessionID: "same-sess",
			Prompt:    "first",
		}, nil)
	})

	<-prov.entered

	// Second concurrent turn on the same session must immediately fail with ErrSessionBusy.
	_, err2 := rt.RunTurn(t.Context(), engine.TurnInput{
		SessionID: "same-sess",
		Prompt:    "second",
	}, nil)
	if !errors.Is(err2, engine.ErrSessionBusy) {
		t.Fatalf("expected ErrSessionBusy, got %v", err2)
	}

	// Cancel the active turn and verify next turn succeeds.
	rt.Engine.Cancel("same-sess")
	wg.Wait()
	if err1 == nil {
		// Cancellation may finish cleanly with StopReason="cancelled" or context error.
	}
	if got := prov.calls.Load(); got != 1 {
		t.Fatalf("expected only 1 call to provider during contention, got %d", got)
	}

	trace, err := rt.RunTurn(t.Context(), engine.TurnInput{
		SessionID: "same-sess",
		Prompt:    "third",
	}, nil)
	if err != nil || trace.StopReason != "end_turn" {
		t.Fatalf("subsequent turn failed: trace=%+v err=%v", trace, err)
	}
}
