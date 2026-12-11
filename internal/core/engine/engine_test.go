package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/llm"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/security"
	"github.com/zhimoe/goru/internal/store"
	"github.com/zhimoe/goru/internal/tools"
)

func newTestEngineWithSQLite(t *testing.T, ws string) (*Engine, store.Store) {
	t.Helper()
	st, err := store.NewSQLite(filepath.Join(t.TempDir(), "goru.db"))
	if err != nil {
		t.Fatalf("NewSQLite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := config.Default()
	cfg.Workspace = ws
	eng := New(Dependencies{
		Config:   cfg,
		Store:    st,
		Registry: tools.NewRegistry(),
		Policy:   security.NewPolicyEngine(ws, config.PermissionsConfig{Mode: "full-auto"}),
	})
	return eng, st
}

func seedTwoMessageBranch(t *testing.T, st store.Store, sid string) (m1ID, m2ID string) {
	t.Helper()
	now := time.Now().UTC()
	if err := st.CreateSession(t.Context(), protocol.Session{ID: sid, Title: "rewind-test", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	m1ID, m2ID = "m1", "m2"
	if err := st.AppendMessage(t.Context(), protocol.Message{ID: m1ID, SessionID: sid, Role: protocol.RoleUser, Content: "u1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendMessage(t.Context(), protocol.Message{ID: m2ID, ParentID: m1ID, SessionID: sid, Role: protocol.RoleAssistant, Content: "a1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return m1ID, m2ID
}

func TestRewindFailureSemanticsAndRetry(t *testing.T) {
	t.Run("missing_blob_leaves_head_unchanged", func(t *testing.T) {
		ws := t.TempDir()
		eng, st := newTestEngineWithSQLite(t, ws)
		m1, m2 := seedTwoMessageBranch(t, st, "s-missing")

		p := filepath.Join(ws, "a.txt")
		if err := os.WriteFile(p, []byte("v2"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveFileSnapshot(t.Context(), protocol.FileSnapshot{
			ID: "sn1", SessionID: "s-missing", MessageID: m2, Path: p,
			BeforeExist: true, BeforeHash: "nonexistent-hash", AfterExist: true, CreatedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}

		restored, err := eng.Rewind(t.Context(), "s-missing", m1)
		if err == nil || restored != 0 {
			t.Fatalf("expected error and restored=0 for missing blob, got restored=%d err=%v", restored, err)
		}
		sess, _ := st.GetSession(t.Context(), "s-missing")
		if sess.HeadEventID != m2 {
			t.Fatalf("head moved on failed rewind: got %q want %q", sess.HeadEventID, m2)
		}
	})

	t.Run("oversized_before_image_fails_preflight", func(t *testing.T) {
		ws := t.TempDir()
		eng, st := newTestEngineWithSQLite(t, ws)
		m1, m2 := seedTwoMessageBranch(t, st, "s-oversized")

		p := filepath.Join(ws, "big.bin")
		if err := os.WriteFile(p, []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveFileSnapshot(t.Context(), protocol.FileSnapshot{
			ID: "sn1", SessionID: "s-oversized", MessageID: m2, Path: p,
			BeforeExist: true, BeforeHash: "", AfterExist: true, CreatedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}

		restored, err := eng.Rewind(t.Context(), "s-oversized", m1)
		if err == nil || restored != 0 {
			t.Fatalf("expected error for missing oversized before-image, got restored=%d err=%v", restored, err)
		}
		sess, _ := st.GetSession(t.Context(), "s-oversized")
		if sess.HeadEventID != m2 {
			t.Fatalf("head moved on oversized rewind failure: got %q want %q", sess.HeadEventID, m2)
		}
	})

	t.Run("delete_failure_leaves_head_unchanged", func(t *testing.T) {
		ws := t.TempDir()
		eng, st := newTestEngineWithSQLite(t, ws)
		m1, m2 := seedTwoMessageBranch(t, st, "s-del")

		// Non-empty directory at sn.Path makes os.Remove fail.
		dirPath := filepath.Join(ws, "nonempty")
		if err := os.MkdirAll(filepath.Join(dirPath, "child"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveFileSnapshot(t.Context(), protocol.FileSnapshot{
			ID: "sn1", SessionID: "s-del", MessageID: m2, Path: dirPath,
			BeforeExist: false, AfterExist: true, CreatedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}

		restored, err := eng.Rewind(t.Context(), "s-del", m1)
		if err == nil || restored != 0 {
			t.Fatalf("expected delete error and restored=0, got restored=%d err=%v", restored, err)
		}
		sess, _ := st.GetSession(t.Context(), "s-del")
		if sess.HeadEventID != m2 {
			t.Fatalf("head moved on delete failure: got %q want %q", sess.HeadEventID, m2)
		}
	})

	t.Run("second_file_failure_reports_partial_and_retries_cleanly", func(t *testing.T) {
		ws := t.TempDir()
		eng, st := newTestEngineWithSQLite(t, ws)
		m1, m2 := seedTwoMessageBranch(t, st, "s-partial")

		// Snapshots are applied in reverse order: sn2 runs first, sn1 runs second.
		f1 := filepath.Join(ws, "first_fail.txt")
		f2 := filepath.Join(ws, "second_ok.txt")
		if err := os.WriteFile(f2, []byte("v2"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Make f1 a non-empty directory so atomic rename onto f1 fails on the second step.
		if err := os.MkdirAll(filepath.Join(f1, "blocker"), 0o755); err != nil {
			t.Fatal(err)
		}

		h1, err := st.PutBlob(t.Context(), []byte("orig1"))
		if err != nil {
			t.Fatal(err)
		}
		h2, err := st.PutBlob(t.Context(), []byte("orig2"))
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		if err := st.SaveFileSnapshot(t.Context(), protocol.FileSnapshot{
			ID: "sn1", SessionID: "s-partial", MessageID: m2, Path: f1,
			BeforeExist: true, BeforeHash: h1, AfterExist: true, CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveFileSnapshot(t.Context(), protocol.FileSnapshot{
			ID: "sn2", SessionID: "s-partial", MessageID: m2, Path: f2,
			BeforeExist: true, BeforeHash: h2, AfterExist: true, CreatedAt: now.Add(time.Millisecond),
		}); err != nil {
			t.Fatal(err)
		}

		restored, err := eng.Rewind(t.Context(), "s-partial", m1)
		if err == nil {
			t.Fatalf("expected failure on second file")
		}
		if restored != 1 {
			t.Fatalf("expected partial progress restored=1, got %d", restored)
		}
		sess, _ := st.GetSession(t.Context(), "s-partial")
		if sess.HeadEventID != m2 {
			t.Fatalf("head must not move on partial failure: got %q want %q", sess.HeadEventID, m2)
		}

		// Clear blocker and retry: rewind succeeds and updates head.
		if err := os.RemoveAll(f1); err != nil {
			t.Fatal(err)
		}
		restored, err = eng.Rewind(t.Context(), "s-partial", m1)
		if err != nil || restored != 2 {
			t.Fatalf("retry rewind failed: restored=%d err=%v", restored, err)
		}
		sess, _ = st.GetSession(t.Context(), "s-partial")
		if sess.HeadEventID != m1 {
			t.Fatalf("head should move to %q after retry, got %q", m1, sess.HeadEventID)
		}
		got1, _ := os.ReadFile(f1)
		got2, _ := os.ReadFile(f2)
		if string(got1) != "orig1" || string(got2) != "orig2" {
			t.Fatalf("unexpected restored contents: f1=%q f2=%q", string(got1), string(got2))
		}
	})
}

type alwaysToolProvider struct{}

func (alwaysToolProvider) Name() string { return "always-tool" }
func (alwaysToolProvider) Stream(_ context.Context, _ llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	return llm.Response{
		ToolCalls: []protocol.ToolCall{{
			ID:        "tc",
			Name:      "noop",
			Arguments: map[string]any{},
		}},
	}, nil
}

func TestMaxTurnsTerminalStopReason(t *testing.T) {
	ws := t.TempDir()
	eng, st := newTestEngineWithSQLite(t, ws)
	eng.registry.Register(&tools.FuncTool{
		ToolName: "noop",
		Risk:     protocol.RiskRead,
		ExecuteFn: func(_ context.Context, _ map[string]any) (string, error) {
			return "ok", nil
		},
	})
	eng.SetProvider("mock", "mock-model", alwaysToolProvider{})

	var doneStopReason string
	trace, err := eng.RunTurn(t.Context(), TurnInput{
		SessionID: "s-maxturns",
		Prompt:    "keep calling noop",
		MaxTurns:  2,
	}, func(ev protocol.Event) {
		if ev.Type == protocol.EventDone {
			doneStopReason, _ = ev.Payload["stop_reason"].(string)
		}
	})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if trace.StopReason != "max_turns" {
		t.Fatalf("trace.StopReason = %q, want max_turns", trace.StopReason)
	}
	if doneStopReason != "max_turns" {
		t.Fatalf("EventDone stop_reason = %q, want max_turns", doneStopReason)
	}
	traces, err := st.ListTraces(t.Context(), "s-maxturns", 10)
	if err != nil || len(traces) != 1 || traces[0].StopReason != "max_turns" {
		t.Fatalf("stored trace mismatch: traces=%+v err=%v", traces, err)
	}
}
