package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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

type failingPersistStore struct {
	store.Store
	failTrace error
	failAudit error
}

func (f *failingPersistStore) SaveTrace(ctx context.Context, trace protocol.TurnTrace) error {
	if f.failTrace != nil {
		return f.failTrace
	}
	return f.Store.SaveTrace(ctx, trace)
}

func (f *failingPersistStore) AppendAudit(ctx context.Context, evt protocol.AuditEvent) error {
	if f.failAudit != nil {
		return f.failAudit
	}
	return f.Store.AppendAudit(ctx, evt)
}

type okProvider struct{}

func (okProvider) Name() string { return "ok" }
func (okProvider) Stream(_ context.Context, _ llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	return llm.Response{Text: "hi", StopReason: "end_turn"}, nil
}

func TestAuditAndTracePersistenceUnderCancelAndFailure(t *testing.T) {
	t.Run("cancelled_context_still_persists_audit_and_trace", func(t *testing.T) {
		ws := t.TempDir()
		eng, st := newTestEngineWithSQLite(t, ws)
		eng.auditor = &security.Auditor{Store: st}

		cancelledCtx, cancel := context.WithCancel(t.Context())
		cancel()

		if err := eng.auditor.Record(cancelledCtx, protocol.AuditEvent{
			SessionID: "s-cancel",
			TurnID:    "t1",
			Category:  "tool",
			Action:    "write_file",
			Outcome:   "allow",
		}); err != nil {
			t.Fatalf("Auditor.Record under cancelled ctx failed: %v", err)
		}
		audits, err := st.ListAudit(t.Context(), "s-cancel", 10)
		if err != nil || len(audits) != 1 {
			t.Fatalf("expected persisted audit under cancelled ctx, got %+v err=%v", audits, err)
		}

		// finishTurn under cancelled ctx must still save trace.
		_, err = eng.finishTurn(cancelledCtx, protocol.TurnTrace{
			TurnID:     "t1",
			SessionID:  "s-cancel",
			StopReason: "cancelled",
			StartedAt:  time.Now().UTC(),
		}, nil, nil)
		if err != nil {
			t.Fatalf("finishTurn under cancelled ctx failed: %v", err)
		}
		traces, err := st.ListTraces(t.Context(), "s-cancel", 10)
		if err != nil || len(traces) != 1 {
			t.Fatalf("expected persisted trace under cancelled ctx, got %+v err=%v", traces, err)
		}
	})

	t.Run("store_write_failure_surfaces_redacted_error_and_marks_unpersisted", func(t *testing.T) {
		ws := t.TempDir()
		base := store.NewMemory()
		fs := &failingPersistStore{
			Store:     base,
			failTrace: errors.New("disk full for secret-token-999999"),
			failAudit: errors.New("audit io fail for secret-token-999999"),
		}
		redactor := security.NewRedactor("secret-token-999999")
		auditor := &security.Auditor{Store: fs, Redactor: redactor}

		if err := auditor.Record(t.Context(), protocol.AuditEvent{
			SessionID: "s-fail",
			TurnID:    "t-fail",
			Category:  "tool",
			Action:    "write_file",
			Outcome:   "allow",
		}); err == nil || strings.Contains(err.Error(), "secret-token-999999") {
			t.Fatalf("expected redacted audit error, got %v", err)
		}

		cfg := config.Default()
		cfg.Workspace = ws
		eng := New(Dependencies{
			Config:       cfg,
			Provider:     okProvider{},
			ProviderName: "ok",
			Model:        "m1",
			Store:        fs,
			Registry:     tools.NewRegistry(),
			Policy:       security.NewPolicyEngine(ws, config.PermissionsConfig{Mode: "full-auto"}),
			Redactor:     redactor,
			Auditor:      auditor,
		})

		var errEvents []protocol.Event
		var donePersisted any
		_, err := eng.RunTurn(t.Context(), TurnInput{
			SessionID: "s-fail",
			Prompt:    "hello",
		}, func(ev protocol.Event) {
			if ev.Type == protocol.EventError {
				errEvents = append(errEvents, ev)
			}
			if ev.Type == protocol.EventDone {
				donePersisted = ev.Payload["trace_persisted"]
			}
		})
		if err == nil {
			t.Fatalf("expected persistence error returned from RunTurn")
		}
		if strings.Contains(err.Error(), "secret-token-999999") {
			t.Fatalf("secret leaked in persistence error: %v", err)
		}
		if donePersisted != false {
			t.Fatalf("expected EventDone trace_persisted=false, got %v", donePersisted)
		}
		if len(errEvents) == 0 || errEvents[0].Payload["operation"] != "save_trace" {
			t.Fatalf("expected structured save_trace error event, got %+v", errEvents)
		}
	})
}

type repeatFailToolProvider struct{}

func (repeatFailToolProvider) Name() string { return "repeat-fail" }
func (repeatFailToolProvider) Stream(_ context.Context, _ llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	return llm.Response{
		ToolCalls: []protocol.ToolCall{{
			ID:        "tc-fail",
			Name:      "fail_cmd",
			Arguments: map[string]any{},
		}},
	}, nil
}

func TestRepeatedToolErrorTriggersLoopDetected(t *testing.T) {
	ws := t.TempDir()
	eng, _ := newTestEngineWithSQLite(t, ws)
	eng.registry.Register(&tools.FuncTool{
		ToolName: "fail_cmd",
		Risk:     protocol.RiskExec,
		ExecuteFn: func(_ context.Context, _ map[string]any) (string, error) {
			return "", errors.New("command failed (status=exit_error exit_code=1): exit status 1")
		},
	})
	eng.SetProvider("mock", "mock-model", repeatFailToolProvider{})

	trace, err := eng.RunTurn(t.Context(), TurnInput{
		SessionID: "s-loop",
		Prompt:    "run failing command",
		MaxTurns:  10,
	}, nil)
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if trace.StopReason != "loop_detected" {
		t.Fatalf("trace.StopReason = %q, want loop_detected", trace.StopReason)
	}
	if trace.Steps != 4 {
		t.Fatalf("expected loop stop after 4 failing steps, got %d", trace.Steps)
	}
}
