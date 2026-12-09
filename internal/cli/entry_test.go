package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhimoe/aglet/internal/config"
)

func TestInitCompetingAndEntryErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	results := make(chan int, 2)
	for range 2 {
		go func() { results <- Run([]string{"config", "init", "--path", path}) }()
	}
	a, b := <-results, <-results
	if !((a == 0 && b == 2) || (a == 2 && b == 0)) {
		t.Fatalf("exit codes %d %d", a, b)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != config.ExampleJSON {
		t.Fatal("incomplete config", err)
	}
	for _, args := range [][]string{{"run", "--yes", "--deny"}, {"config", "show", "--config", path + ".missing"}} {
		if Run(args) != 2 {
			t.Fatal(args)
		}
	}
}

func TestEntryFailureExitCodes(t *testing.T) {
	cfg := config.Defaults()
	cfg.Workspace = t.TempDir()
	cfg.SessionDB = filepath.Join(cfg.Workspace, "sessions.db")
	cfg.Context.InstructionFiles = []string{}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.Workspace, "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := Run([]string{"sessions", "export", "--config", path, "absent"}); got != 1 {
		t.Fatalf("missing session: %d", got)
	}
	t.Setenv("DEEPSEEK_API_KEY", "fixture-key")
	output, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	prev := os.Stdout
	os.Stdout = output
	t.Cleanup(func() { os.Stdout = prev })
	if got := Run([]string{"run", "--json", "--config", path, "hello"}); got != 1 {
		t.Fatalf("failed output: %d", got)
	}
}
