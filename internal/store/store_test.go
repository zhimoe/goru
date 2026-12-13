package store

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/zhimoe/goru/internal/protocol"
)

func runStoreSuite(t *testing.T, st Store) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC()

	sess := protocol.Session{
		ID:             "sess-1",
		Title:          "Test Session",
		Workspace:      "/tmp/ws",
		Provider:       "deepseek",
		Model:          "deepseek-chat",
		PermissionMode: "plan",
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	storedSess, err := st.GetSession(ctx, sess.ID)
	if err != nil || storedSess.PermissionMode != "plan" {
		t.Fatalf("permission mode round-trip = %q, %v", storedSess.PermissionMode, err)
	}

	m1 := protocol.Message{
		ID:        "m1",
		SessionID: sess.ID,
		Role:      protocol.RoleUser,
		Content:   "hello",
		CreatedAt: now.Add(time.Millisecond),
	}
	m2 := protocol.Message{
		ID:        "m2",
		ParentID:  "m1",
		SessionID: sess.ID,
		Role:      protocol.RoleAssistant,
		Content:   "hi there",
		CreatedAt: now.Add(2 * time.Millisecond),
	}
	m2Branch := protocol.Message{
		ID:        "m2b",
		ParentID:  "m1",
		SessionID: sess.ID,
		Role:      protocol.RoleAssistant,
		Content:   "branched reply",
		CreatedAt: now.Add(3 * time.Millisecond),
	}
	for _, m := range []protocol.Message{m1, m2, m2Branch} {
		if err := st.AppendMessage(ctx, m); err != nil {
			t.Fatalf("AppendMessage %s: %v", m.ID, err)
		}
	}

	branch, err := st.ListBranch(ctx, sess.ID, "")
	if err != nil {
		t.Fatalf("ListBranch: %v", err)
	}
	if len(branch) != 2 || branch[0].ID != "m1" || branch[1].ID != "m2b" {
		t.Fatalf("unexpected head branch: %+v", branch)
	}

	oldBranch, err := st.ListBranch(ctx, sess.ID, "m2")
	if err != nil {
		t.Fatalf("ListBranch(m2): %v", err)
	}
	if len(oldBranch) != 2 || oldBranch[1].ID != "m2" {
		t.Fatalf("unexpected old branch: %+v", oldBranch)
	}

	if err := st.CreateSession(ctx, protocol.Session{ID: "other", Workspace: sess.Workspace}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendMessage(ctx, protocol.Message{ID: "foreign", SessionID: "other"}); err != nil {
		t.Fatal(err)
	}
	for _, head := range []string{"foreign", "missing"} {
		if branch, err := st.ListBranch(ctx, sess.ID, head); !errors.Is(err, ErrInvalidBranch) || len(branch) != 0 {
			t.Fatalf("invalid branch %s: %+v, %v", head, branch, err)
		}
	}
	hash, err := st.PutBlob(ctx, []byte("file-content"))
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	got, err := st.GetBlob(ctx, hash)
	if err != nil || string(got) != "file-content" {
		t.Fatalf("GetBlob: got %q err %v", string(got), err)
	}

	if err := st.AppendAudit(ctx, protocol.AuditEvent{
		ID:        "a1",
		Timestamp: now,
		SessionID: sess.ID,
		Category:  "tool",
		Action:    "read_file",
		Outcome:   "allow",
	}); err != nil {
		t.Fatalf("AppendAudit: %v", err)
	}
	audits, err := st.ListAudit(ctx, sess.ID, 10)
	if err != nil || len(audits) != 1 || audits[0].Action != "read_file" {
		t.Fatalf("ListAudit: %+v err %v", audits, err)
	}
}

func TestMemoryStore(t *testing.T) {
	st := NewMemory()
	defer st.Close()
	runStoreSuite(t, st)
}

func TestSQLiteStore(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := NewSQLite(dbPath)
	if err != nil {
		t.Fatalf("NewSQLite: %v", err)
	}
	defer st.Close()
	runStoreSuite(t, st)
}

func TestWorkspaceIsolation(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "shared.db")
	open := func(root string) *SQLiteStore {
		st, err := NewWorkspaceSQLite(path, root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := st.Close(); err != nil {
				t.Error(err)
			}
		})
		return st
	}
	a, b := open("a"), open("b")
	if err := a.CreateSession(ctx, protocol.Session{ID: "s", Workspace: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := a.AppendMessage(ctx, protocol.Message{ID: "m", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	if err := a.AppendAudit(ctx, protocol.AuditEvent{ID: "audit", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	if sessions, err := b.ListSessions(ctx, 1); err != nil || len(sessions) != 0 {
		t.Fatalf("foreign sessions: %v, %v", sessions, err)
	}
	if _, err := b.GetMessage(ctx, "m"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign message: %v", err)
	}
	if _, err := b.ListBranch(ctx, "s", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign branch: %v", err)
	}
	if err := b.SaveTurnRun(ctx, protocol.TurnRun{SessionID: "s", TurnID: "run"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign run: %v", err)
	}
	if err := b.DeleteSession(ctx, "s"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign delete: %v", err)
	}
	if err := a.DeleteSession(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	if err := b.CreateSession(ctx, protocol.Session{ID: "s", Workspace: "b"}); err != nil {
		t.Fatal(err)
	}
	for st, want := range map[*SQLiteStore]int{a: 1, b: 0} {
		if events, err := st.ListAudit(ctx, "", 10); err != nil || len(events) != want {
			t.Fatalf("audit after reuse: %v, %v", events, err)
		}
	}
}

func TestConcurrentEventPersistence(t *testing.T) {
	st, err := NewWorkspaceSQLite(filepath.Join(t.TempDir(), "events.db"), "ws")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	t.Run("connections", func(t *testing.T) {
		for range 4 {
			conn, err := st.db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			var timeout, fk int
			if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
				t.Errorf("timeout=%d err=%v", timeout, err)
			}
			if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
				t.Errorf("foreign_keys=%d err=%v", fk, err)
			}
		}
	})
	var wg sync.WaitGroup
	for _, sid := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		if err := st.CreateSession(ctx, protocol.Session{ID: sid, Workspace: "ws"}); err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			for i := int64(1); i <= 128; i++ {
				if err := st.AppendEvent(ctx, protocol.Event{SessionID: sid, Seq: i}); err != nil {
					t.Error(err)
					return
				}
			}
			replay, err := st.EventsAfter(ctx, sid, 1)
			if err != nil || len(replay) != 127 {
				t.Errorf("%s: %d events, %v", sid, len(replay), err)
			}
		})
	}
	wg.Wait()
}

func TestSearchMessagesAndOrphanBlobCleanup(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "search.db")
	stA, err := NewWorkspaceSQLite(dbPath, "ws-a")
	if err != nil {
		t.Fatal(err)
	}
	defer stA.Close()
	stB, err := NewWorkspaceSQLite(dbPath, "ws-b")
	if err != nil {
		t.Fatal(err)
	}
	defer stB.Close()

	ctx := t.Context()
	now := time.Now().UTC()
	if err := stA.CreateSession(ctx, protocol.Session{ID: "sa1", Workspace: "ws-a", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := stA.CreateSession(ctx, protocol.Session{ID: "sa2", Workspace: "ws-a", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := stB.CreateSession(ctx, protocol.Session{ID: "sb1", Workspace: "ws-b", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, msg := range []protocol.Message{
		{ID: "m1", SessionID: "sa1", Role: protocol.RoleUser, Content: "Refactor authentication middleware", Thinking: "检查缓存策略", CreatedAt: now},
		{ID: "m2", SessionID: "sa2", Role: protocol.RoleAssistant, Content: "部署成功", CreatedAt: now.Add(time.Second)},
	} {
		if err := stA.AppendMessage(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	if err := stB.AppendMessage(ctx, protocol.Message{ID: "mb1", SessionID: "sb1", Role: protocol.RoleUser, Content: "authentication secret in ws-b", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}

	// FTS5 trigram query (>= 3 runes) isolated to ws-a.
	hits, err := stA.SearchMessages(ctx, "authentication", 10)
	if err != nil || len(hits) != 1 || hits[0].SessionID != "sa1" {
		t.Fatalf("expected sa1 hit for authentication, got %+v err=%v", hits, err)
	}
	// Thinking field match via FTS5.
	hits, err = stA.SearchMessages(ctx, "缓存策略", 10)
	if err != nil || len(hits) != 1 || hits[0].SessionID != "sa1" {
		t.Fatalf("expected thinking hit for 缓存策略, got %+v err=%v", hits, err)
	}
	// Short (<3 runes) fallback query.
	hits, err = stA.SearchMessages(ctx, "部署", 10)
	if err != nil || len(hits) != 1 || hits[0].SessionID != "sa2" {
		t.Fatalf("expected short-query hit for 部署, got %+v err=%v", hits, err)
	}

	// Blob cleanup on session delete: shared blob stays, exclusive blob removed.
	sharedHash, err := stA.PutBlob(ctx, []byte("shared-content"))
	if err != nil {
		t.Fatal(err)
	}
	exclusiveHash, err := stA.PutBlob(ctx, []byte("exclusive-content"))
	if err != nil {
		t.Fatal(err)
	}
	if err := stA.SaveFileSnapshot(ctx,
		protocol.FileSnapshot{ID: "sn1", SessionID: "sa1", MessageID: "m1", Path: "a.go", BeforeExist: true, BeforeHash: sharedHash, AfterExist: true, AfterHash: exclusiveHash, CreatedAt: now},
	); err != nil {
		t.Fatal(err)
	}
	if err := stA.SaveFileSnapshot(ctx,
		protocol.FileSnapshot{ID: "sn2", SessionID: "sa2", MessageID: "m2", Path: "b.go", BeforeExist: true, BeforeHash: sharedHash, AfterExist: true, AfterHash: sharedHash, CreatedAt: now},
	); err != nil {
		t.Fatal(err)
	}
	if err := stA.DeleteSession(ctx, "sa1"); err != nil {
		t.Fatal(err)
	}
	if _, err := stA.GetBlob(ctx, exclusiveHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected exclusive blob cleaned up, got err=%v", err)
	}
	if _, err := stA.GetBlob(ctx, sharedHash); err != nil {
		t.Fatalf("expected shared blob retained, got err=%v", err)
	}
	// FTS trigger should have removed sa1's messages.
	hits, err = stA.SearchMessages(ctx, "authentication", 10)
	if err != nil || len(hits) != 0 {
		t.Fatalf("expected deleted session removed from FTS, got %+v err=%v", hits, err)
	}
}
