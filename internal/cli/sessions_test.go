package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	sessionstore "github.com/zhimoe/aglet/internal/session"
)

func TestSessionActions(t *testing.T) {
	store, err := sessionstore.Open(filepath.Join(t.TempDir(), "sessions #.db"), "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := t.Context()
	if _, err := store.Ensure(ctx, "original"); err != nil {
		t.Fatal(err)
	}
	sess, err := store.Get(ctx, "original")
	if err != nil {
		t.Fatal(err)
	}
	ev := adksession.NewEvent(ctx, "turn")
	ev.Author = "user"
	ev.Content = genai.NewContentFromText("persist this message", genai.RoleUser)
	if err := store.Service.AppendEvent(ctx, sess, ev); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	action := func(verb string, args ...string) string {
		t.Helper()
		output.Reset()
		if err := runSessionsAction(ctx, store, &output, verb, args); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(output.String())
	}

	action("rename", "original", "Original name")
	if got := action("list"); !strings.Contains(got, "Original name") || !strings.Contains(got, "persist this message") {
		t.Fatalf("list = %q", got)
	}
	if got := action("fork", "original", "forked"); got != "forked" {
		t.Fatalf("fork = %q", got)
	}
	action("delete", "original")
	var exported sessionstore.Export
	if err := json.Unmarshal([]byte(action("export", "forked")), &exported); err != nil || len(exported.Events) != 1 {
		t.Fatalf("export = %#v, %v", exported, err)
	}
	if exported.Events[0].Content.Parts[0].Text != "persist this message" {
		t.Fatalf("exported event = %#v", exported.Events[0])
	}
	if latest, err := store.LatestID(ctx); err != nil || latest != "forked" {
		t.Fatalf("latest = %q, %v", latest, err)
	}
}
