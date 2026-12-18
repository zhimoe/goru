package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/zhimoe/mote/internal/protocol"
)

func TestQueueRollbackAndFinalRun(t *testing.T) {
	ctx := t.Context()
	db, err := NewSQLite(filepath.Join(t.TempDir(), "q.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, st := range []Store{NewMemory(), db} {
		if err := st.CreateSession(ctx, protocol.Session{ID: "s"}); err != nil {
			t.Fatal(err)
		}
		run := protocol.TurnRun{TurnID: "t", SessionID: "s", Status: "finished"}
		if err := st.SaveTurnRun(ctx, run); err != nil {
			t.Fatal(err)
		}
		run.Status = "running"
		if err := st.SaveTurnRun(ctx, run); !errors.Is(err, ErrJobBusy) {
			t.Fatalf("reopened final run: %v", err)
		}
	}
	if err := db.QueueSteer(ctx, "s", "id", "original"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("CREATE TRIGGER fail_edit BEFORE UPDATE ON queued_steers BEGIN SELECT RAISE(ABORT,'forced'); END"); err != nil {
		t.Fatal(err)
	}
	if err := db.EditQueued(ctx, protocol.QueuedPrompt{Kind: "steer", SessionID: "s", ID: "id", Text: "lost"}, 1); err == nil {
		t.Fatal("expected failure")
	}
	rev, err := db.QueueRevision(ctx, "s")
	if err != nil || rev != 1 {
		t.Fatalf("revision after rollback: %d, %v", rev, err)
	}
	items, err := db.PendingSteers(ctx, "s")
	if err != nil || len(items) != 1 || items[0].Content != "original" {
		t.Fatalf("contents after rollback: %v %v", items, err)
	}
}
