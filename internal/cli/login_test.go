package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/config"
)

func TestLoginNonInteractiveDeepSeek(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	var out, fail bytes.Buffer
	err := runLogin([]string{
		"-provider", "deepseek",
		"-api-key", "sk-test",
		"-model", "deepseek-flash",
		"-thinking", "high",
	}, strings.NewReader(""), &out, &fail)
	if err != nil {
		t.Fatalf("runLogin: %v (%s)", err, fail.String())
	}
	creds, err := config.LoadCredentials()
	if err != nil {
		t.Fatal(err)
	}
	entry := creds.Providers["deepseek"]
	if entry.APIKey != "sk-test" || entry.Model != "deepseek-flash" ||
		entry.ReasoningEffort != "high" || creds.DefaultProvider != "deepseek" {
		t.Fatalf("credential = %+v default=%s", entry, creds.DefaultProvider)
	}
}

func TestLoginNonInteractiveCustomKeyless(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	var out, fail bytes.Buffer
	err := runLogin([]string{
		"-provider", "local",
		"-base-url", "http://127.0.0.1:1234/v1",
		"-model", "qwen3",
	}, strings.NewReader(""), &out, &fail)
	if err != nil {
		t.Fatalf("runLogin: %v (%s)", err, fail.String())
	}
	cfg, _, err := config.Load(t.TempDir(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	prof := cfg.Profiles["local"]
	if !prof.Keyless() || prof.BaseURL != "http://127.0.0.1:1234/v1" || prof.Model != "qwen3" {
		t.Fatalf("profile = %+v", prof)
	}
}
