package session

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func TestListPreview(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(filepath.Join(dir, "sessions.db"), "aglet", "local")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	id1, err := store.Ensure(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ensure(ctx, "s2"); err != nil {
		t.Fatal(err)
	}
	sess, err := store.Get(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	ev := session.NewEvent(ctx, "inv-1")
	ev.Author = "user"
	ev.Content = genai.NewContentFromText("hello preview text", genai.RoleUser)
	if err := store.Service.AppendEvent(ctx, sess, ev); err != nil {
		t.Fatal(err)
	}
	infos, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 2 {
		t.Fatalf("infos = %#v", infos)
	}
	found := false
	for _, in := range infos {
		if in.ID == id1 {
			found = true
			if in.Events != 1 || in.Preview != "hello preview text" {
				t.Fatalf("info = %#v", in)
			}
		}
	}
	if !found {
		t.Fatalf("session %s missing: %#v", id1, infos)
	}
}

func TestConcurrentStoreOpenAndLatest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	const instances = 4
	var wg sync.WaitGroup
	ready := make(chan struct{})
	for i := range instances {
		wg.Go(func() {
			<-ready
			s, err := Open(path, "", "")
			if err != nil {
				t.Error(err)
				return
			}
			defer s.Close()
			if _, err := s.Ensure(t.Context(), fmt.Sprint(i)); err != nil {
				t.Error(err)
			}
		})
	}
	close(ready)
	wg.Wait()

	s, err := Open(path, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var journal string
	var busy int
	if err := s.DB.Raw("PRAGMA journal_mode").Scan(&journal).Error; err != nil || journal != "wal" {
		t.Fatalf("journal mode = %q, %v", journal, err)
	}
	if err := s.DB.Raw("PRAGMA busy_timeout").Scan(&busy).Error; err != nil || busy != 5000 {
		t.Fatalf("busy timeout = %d, %v", busy, err)
	}
	infos, err := s.List(t.Context())
	if err != nil || len(infos) != instances {
		t.Fatalf("sessions = %v, %v", infos, err)
	}
	id, err := s.LatestID(t.Context())
	if err != nil || id != infos[len(infos)-1].ID {
		t.Fatalf("latest = %q, %v", id, err)
	}
}
