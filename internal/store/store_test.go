package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zhimoe/goru/internal/protocol"
)

func runStoreSuite(t *testing.T, st Store) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC()

	sess := protocol.Session{
		ID:        "sess-1",
		Title:     "Test Session",
		Workspace: "/tmp/ws",
		Provider:  "deepseek",
		Model:     "deepseek-chat",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession: %v", err)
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
