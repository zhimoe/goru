package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhimoe/mote/internal/protocol"
)

func TestFirstUserMessage(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	seed := func(t *testing.T, st Store, ws string) {
		t.Helper()
		if err := st.CreateSession(ctx, protocol.Session{ID: "s1", Title: "CLI Session", Workspace: ws, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		msgs := []protocol.Message{
			{ID: "m1", SessionID: "s1", Role: protocol.RoleUser, Kind: "steer", Content: "steer instruction", CreatedAt: now},
			{ID: "m2", SessionID: "s1", Role: protocol.RoleUser, Content: "   \n", CreatedAt: now},
			{ID: "m3", SessionID: "s1", Role: protocol.RoleUser, Content: "first real prompt\nsecond line", CreatedAt: now},
			{ID: "m4", SessionID: "s1", Role: protocol.RoleUser, Content: "second prompt", CreatedAt: now},
		}
		for _, msg := range msgs {
			if err := st.AppendMessage(ctx, msg); err != nil {
				t.Fatal(err)
			}
		}
		got, err := st.FirstUserMessage(ctx, "s1")
		if err != nil || got != "first real prompt\nsecond line" {
			t.Fatalf("FirstUserMessage = %q, %v", got, err)
		}
		if _, err := st.FirstUserMessage(ctx, "missing"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing session error = %v, want ErrNotFound", err)
		}
	}
	t.Run("memory", func(t *testing.T) {
		st := NewMemory()
		seed(t, st, "ws")
	})
	t.Run("sqlite", func(t *testing.T) {
		ws := "ws"
		st, err := NewWorkspaceSQLite(filepath.Join(t.TempDir(), "preview.db"), ws)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		seed(t, st, ws)
	})
}
