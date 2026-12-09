package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func TestReviewEntryWithStagedAndEmptyDiff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init")
	t.Setenv("DEEPSEEK_API_KEY", "")
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(config.ExampleJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := os.CreateTemp(t.TempDir(), "review")
	if err != nil {
		t.Fatal(err)
	}
	prev := os.Stdout
	os.Stdout = output
	t.Cleanup(func() { os.Stdout = prev; _ = output.Close() })

	args := []string{"review", "--config", path, "--workspace", dir, "--json"}
	if got := Run(args); got != 0 {
		t.Fatalf("clean review exit = %d", got)
	}
	data, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	var notice struct{ Type, Text string }
	if err := json.Unmarshal(data, &notice); err != nil || notice.Type != "notice" || notice.Text != "no changes to review" {
		t.Fatalf("clean output = %q, error = %v", data, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "staged.txt"), []byte("new content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "staged.txt")
	if got := Run(args); got != 1 {
		t.Fatalf("staged review exit = %d, want missing model key error", got)
	}
}

type failedConfigReader struct{}

func (failedConfigReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestForceConfigWritePreservesOldFileOnFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("old config"), 0o600); err != nil {
		t.Fatal(err)
	}
	content := io.MultiReader(strings.NewReader("partial replacement"), failedConfigReader{})
	if err := writeInitialConfig(path, content, true); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("write error = %v", err)
	}
	check := func(want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("config = %q, want %q, err = %v", data, want, err)
		}
	}
	check("old config")
	if err := writeInitialConfig(path, strings.NewReader("new config"), true); err != nil {
		t.Fatal(err)
	}
	check("new config")
}

func TestReadPromptLimit(t *testing.T) {
	full := strings.Repeat("a", maxPromptBytes)
	for _, input := range []string{"", full, full + "a"} {
		prompt, err := readPrompt(strings.NewReader(input))
		if len(input) > maxPromptBytes {
			if err == nil {
				t.Fatal("accepted oversized prompt")
			}
		} else if err != nil || prompt != input {
			t.Fatalf("input length %d: got %d bytes, err = %v", len(input), len(prompt), err)
		}
	}
}

func TestNegativeLLMCallLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(config.ExampleJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Run([]string{"run", "--config", path, "--max-llm-calls=-1", "hello"}); got != 2 {
		t.Fatalf("negative flag exit code = %d", got)
	}
	if err := os.WriteFile(path, []byte(`{"agent":{"max_llm_calls":-1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := config.Load(path); err == nil || !strings.Contains(err.Error(), "max_llm_calls") {
		t.Fatalf("negative config error = %v", err)
	}
}
