package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/core/engine"
)

func TestExpandMentionsAttachesFile(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("hello from file"), 0600); err != nil {
		t.Fatal(err)
	}
	provider := &capturingProvider{}
	rt, err := New(t.Context(), Options{
		Workspace: ws, InMemoryStore: true, DisableMCP: true,
		ApprovalMode: "auto", CustomProvider: provider,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{
		SessionID: "s", Prompt: "please read @a.txt", ExpandMentions: true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	if len(provider.requests) == 0 {
		t.Fatal("provider was not called")
	}
	user := provider.requests[0].Messages[0]
	if !strings.Contains(user.Content, "<attached-files>") || !strings.Contains(user.Content, "hello from file") {
		t.Fatalf("expanded prompt = %q", user.Content)
	}
	msgs, err := rt.Store.ListBranch(t.Context(), "s", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) == 0 || msgs[0].Metadata["original_prompt"] != "please read @a.txt" {
		t.Fatalf("metadata = %+v", msgs)
	}
}

func TestExpandMentionsQuotedAndCapped(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	ws := t.TempDir()
	if err := os.Mkdir(filepath.Join(ws, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "docs", "a b.txt"), []byte("quoted content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "large.txt"), []byte(strings.Repeat("a", 70<<10)), 0600); err != nil {
		t.Fatal(err)
	}
	provider := &capturingProvider{}
	rt, err := New(t.Context(), Options{
		Workspace: ws, InMemoryStore: true, DisableMCP: true,
		ApprovalMode: "auto", CustomProvider: provider,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{
		SessionID: "s", Prompt: `read @"docs/a b.txt" and @large.txt`, ExpandMentions: true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	user := provider.requests[0].Messages[0].Content
	if !strings.Contains(user, "quoted content") || !strings.Contains(user, "64 KiB file limit") {
		t.Fatalf("expanded prompt missing quoted/capped content (len=%d)", len(user))
	}
}

func TestExpandMentionsSkipsBinaryAndTraversal(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "bin.dat"), []byte{0, 1, 2, 3}, 0600); err != nil {
		t.Fatal(err)
	}
	provider := &capturingProvider{}
	rt, err := New(t.Context(), Options{
		Workspace: ws, InMemoryStore: true, DisableMCP: true,
		ApprovalMode: "auto", CustomProvider: provider,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{
		SessionID: "s", Prompt: "read @bin.dat and @../secret", ExpandMentions: true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	user := provider.requests[0].Messages[0].Content
	attached, _, _ := strings.Cut(user, "</attached-files>")
	if strings.Contains(attached, "\x00") || strings.Contains(attached, "secret") {
		t.Fatalf("unsafe attachment: %q", user)
	}
	if !strings.Contains(attached, "binary file") {
		t.Fatalf("missing binary skip note: %q", user)
	}
}

func TestExpandMentionsHonorsDenyRule(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOTE_CONFIG_DIR", dir)
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"permissions":{"mode":"auto","deny":["read_file(secret.txt)"]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "secret.txt"), []byte("topsecret"), 0600); err != nil {
		t.Fatal(err)
	}
	provider := &capturingProvider{}
	rt, err := New(t.Context(), Options{
		Workspace: ws, ConfigPath: cfg, InMemoryStore: true, DisableMCP: true,
		CustomProvider: provider,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{
		SessionID: "s", Prompt: "read @secret.txt", ExpandMentions: true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	user := provider.requests[0].Messages[0].Content
	if strings.Contains(user, "topsecret") {
		t.Fatalf("deny rule bypassed: %q", user)
	}
	if !strings.Contains(user, "blocked by policy") {
		t.Fatalf("missing policy skip note: %q", user)
	}
}
