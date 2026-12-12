package runtime

import (
	"context"
	"testing"

	"github.com/zhimoe/goru/internal/config"
)

func TestSessionHelpers(t *testing.T) {
	t.Setenv("GORU_CONFIG_DIR", t.TempDir())
	rt, err := New(t.Context(), Options{
		Workspace: t.TempDir(), InMemoryStore: true, DisableMCP: true,
		ApprovalMode: "ask", CustomProvider: &capturingProvider{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	sess, err := rt.NewSession(t.Context(), "first")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Title != "first" || sess.ID == "" {
		t.Fatalf("new session = %+v", sess)
	}
	if err := rt.RenameSession(t.Context(), sess.ID, "renamed"); err != nil {
		t.Fatal(err)
	}
	loaded, msgs, err := rt.LoadSession(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Title != "renamed" || len(msgs) != 0 {
		t.Fatalf("loaded = %+v, msgs=%d", loaded, len(msgs))
	}
	usage, turns, err := rt.SessionUsage(t.Context(), sess.ID)
	if err != nil || turns != 0 || usage.InputTokens != 0 {
		t.Fatalf("usage = %+v, turns=%d, err=%v", usage, turns, err)
	}
}

func TestLogoutProviderSwitchesSession(t *testing.T) {
	t.Setenv("GORU_CONFIG_DIR", t.TempDir())
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	if err := config.SaveCredentials(&config.Credentials{
		DefaultProvider: config.ProviderDeepSeek,
		Providers: map[string]config.ProviderCredential{
			"deepseek": {APIKey: "sk-deepseek"},
			"openai":   {APIKey: "sk-openai"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	rt, err := New(t.Context(), Options{
		Workspace: t.TempDir(), InMemoryStore: true, DisableMCP: true,
		CustomProvider: &capturingProvider{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	sess, err := rt.NewSession(t.Context(), "logout")
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.LogoutProvider(context.Background(), sess.ID, "deepseek")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Removed || res.SwitchedTo != "openai" {
		t.Fatalf("logout result = %+v", res)
	}
	creds, err := config.LoadCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := creds.Providers["deepseek"]; ok {
		t.Fatal("deepseek credential still stored")
	}
	if prov, _ := rt.Engine.SessionModel(sess.ID); prov != "openai" {
		t.Fatalf("session provider = %q, want openai", prov)
	}
}
