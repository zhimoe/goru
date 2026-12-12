package config

import (
	"strings"
	"testing"
)

func TestSaveProviderLoginCustomKeyless(t *testing.T) {
	t.Setenv("GORU_CONFIG_DIR", t.TempDir())
	_, err := SaveProviderLogin(LoginSpec{
		Provider:        "Local",
		BaseURL:         "http://127.0.0.1:1234/v1",
		Model:           "qwen3",
		ReasoningEffort: "low",
	})
	if err != nil {
		t.Fatal(err)
	}
	creds, err := LoadCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if creds.DefaultProvider != "local" {
		t.Fatalf("default provider = %q", creds.DefaultProvider)
	}
	entry, ok := creds.Providers["local"]
	if !ok || entry.RequiresAPIKey == nil || *entry.RequiresAPIKey {
		t.Fatalf("credential = %+v", entry)
	}

	cfg, _, err := Load(t.TempDir(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	prof := cfg.Profiles["local"]
	if prof.BaseURL != "http://127.0.0.1:1234/v1" || prof.Model != "qwen3" || prof.ReasoningEffort != "low" {
		t.Fatalf("profile = %+v", prof)
	}
	if !prof.Keyless() {
		t.Fatalf("expected keyless custom profile: %+v", prof)
	}
}

func TestSaveProviderLoginBuiltinKeyAndDefaults(t *testing.T) {
	t.Setenv("GORU_CONFIG_DIR", t.TempDir())
	t.Setenv("DEEPSEEK_API_KEY", "env-key")
	if _, err := SaveProviderLogin(LoginSpec{Provider: "deepseek", Model: "deepseek-flash"}); err != nil {
		t.Fatal(err)
	}
	creds, err := LoadCredentials()
	if err != nil {
		t.Fatal(err)
	}
	entry := creds.Providers["deepseek"]
	if entry.APIKey != "env-key" || entry.BaseURL != "https://api.deepseek.com/v1" {
		t.Fatalf("entry = %+v", entry)
	}
	cfg, _, err := Load(t.TempDir(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	prof := cfg.Profiles["deepseek"]
	if prof.Provider != ProviderDeepSeek || prof.Model != "deepseek-flash" || prof.ContextWindow != 1000000 {
		t.Fatalf("profile = %+v", prof)
	}
}

func TestThinkingLevels(t *testing.T) {
	if got := ThinkingLevelsFor(ProviderDeepSeek, "deepseek-flash"); strings.Join(got, ",") != "off,low,high,max" {
		t.Fatalf("flash levels = %v", got)
	}
	if got := ThinkingLevelsFor(ProviderDeepSeek, "deepseek-v4-pro"); strings.Join(got, ",") != "off,high,max" {
		t.Fatalf("v4 levels = %v", got)
	}
	if got := ThinkingLevelsFor(ProviderDeepSeek, "deepseek-chat"); len(got) != 0 {
		t.Fatalf("legacy levels = %v", got)
	}
	if got := ThinkingLevelsFor(ProviderOpenAI, "gpt-4.1"); len(got) != 0 {
		t.Fatalf("gpt-4.1 levels = %v", got)
	}
	if got := ThinkingLevelsFor(ProviderOpenAI, "o4-mini"); strings.Join(got, ",") != "low,medium,high" {
		t.Fatalf("o4 levels = %v", got)
	}
	for raw, want := range map[string]string{" none ": "off", "HIGH": "high", "max": "max", "": ""} {
		if got := NormalizeThinkingLevel(raw); got != want {
			t.Fatalf("NormalizeThinkingLevel(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestClampThinkingLevel(t *testing.T) {
	cases := []struct {
		kind  ProviderType
		model string
		level string
		want  string
	}{
		{ProviderDeepSeek, "deepseek-v4-pro", "low", "high"},
		{ProviderDeepSeek, "deepseek-v4-pro", "max", "max"},
		{ProviderDeepSeek, "deepseek-flash", "medium", "high"},
		{ProviderOpenAI, "gpt-4.1", "high", ""},
		{ProviderOpenAI, "o4-mini", "high", "high"},
		{ProviderType("local"), "qwen3", "high", "high"},
		{ProviderType("local"), "qwen3", "", ""},
	}
	for _, tc := range cases {
		if got := ClampThinkingLevel(tc.kind, tc.model, tc.level); got != tc.want {
			t.Fatalf("ClampThinkingLevel(%s, %s, %s) = %q, want %q", tc.kind, tc.model, tc.level, got, tc.want)
		}
	}
}

func TestProviderLoginRejectsBadInput(t *testing.T) {
	t.Setenv("GORU_CONFIG_DIR", t.TempDir())
	cases := []LoginSpec{
		{Provider: "bad name", BaseURL: "http://x", Model: "m"},
		{Provider: "custom", BaseURL: "ftp://example.com", Model: "m"},
		{Provider: "custom", BaseURL: "http://example.com", Model: ""},
	}
	for _, spec := range cases {
		if _, err := SaveProviderLogin(spec); err == nil {
			t.Fatalf("accepted invalid spec %+v", spec)
		}
	}
	t.Setenv("DEEPSEEK_API_KEY", "")
	if _, err := SaveProviderLogin(LoginSpec{Provider: "deepseek", Model: "deepseek-flash"}); err == nil {
		t.Fatal("accepted builtin login without a key")
	}
}
