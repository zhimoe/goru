package store

import (
	"github.com/zhimoe/mote/internal/protocol"
	"path/filepath"
	"testing"
)

func TestBranchAtomicity(t *testing.T) {
	db, err := NewSQLite(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for name, st := range map[string]Store{"memory": NewMemory(), "sqlite": db} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			if err := st.CreateSession(ctx, protocol.Session{ID: "src"}); err != nil {
				t.Fatal(err)
			}
			if err := st.(ContextReplacementStore).SaveContextReplacement(ctx, ContextReplacement{SessionID: "src", MessageID: "old", Replacement: "summary"}); err != nil {
				t.Fatal(err)
			}
			child := protocol.Session{ID: "child", ParentSession: "src", HeadEventID: "b"}
			msgs := []protocol.Message{{ID: "a", SessionID: "child"}, {ID: "a", SessionID: "child", ParentID: "a"}}
			ids := map[string]string{"old": "a"}
			checkFailure := func() {
				t.Helper()
				if err := st.CreateBranch(ctx, child, msgs, ids); err == nil {
					t.Fatal("expected fork failure")
				}
				if _, err := st.GetSession(ctx, "child"); err == nil {
					t.Fatal("partial branch")
				}
				if _, err := st.GetMessage(ctx, "a"); err == nil {
					t.Fatal("partial message")
				}
			}
			checkFailure()
			msgs[1].ID = "b"
			if st == db {
				if _, err := db.db.Exec("CREATE TRIGGER reject_copy BEFORE INSERT ON context_replacements BEGIN SELECT RAISE(ABORT,'forced'); END"); err != nil {
					t.Fatal(err)
				}
				checkFailure()
				if _, err := db.db.Exec("DROP TRIGGER reject_copy"); err != nil {
					t.Fatal(err)
				}
			}
			if err := st.CreateBranch(ctx, child, msgs, ids); err != nil {
				t.Fatal(err)
			}
			if rows, err := st.(ContextReplacementStore).ListContextReplacements(ctx, "child"); err != nil || len(rows) != 1 || rows[0].MessageID != "a" {
				t.Fatalf("copies %v %v", rows, err)
			}
			if rows, err := st.ListBranch(ctx, "child", ""); err != nil || len(rows) != 2 || rows[1].ParentID != "a" {
				t.Fatalf("branch %v %v", rows, err)
			}
		})
	}
}
