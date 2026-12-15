package coding

import (
	"github.com/zhimoe/mote/internal/tools"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCommandScope(t *testing.T) {
	r := tools.NewRegistry()
	RegisterShell(r, t.TempDir(), nil, nil)
	shell, _ := r.Get("run_command")
	if _, err := shell.Execute(t.Context(), map[string]any{"cwd": t.TempDir(), "command": "echo ok"}); err == nil {
		t.Error("outside cwd")
	}
	if runtime.GOOS == "windows" {
		return
	}
	t.Setenv("MOTE_SERVE_TOKEN", "sentinel")
	if out, _ := shell.Execute(t.Context(), map[string]any{"command": "echo $MOTE_SERVE_TOKEN"}); strings.Contains(out, "sentinel") {
		t.Error("inherited token")
	}
}
func TestCommitScope(t *testing.T) {
	ws := t.TempDir()
	git := func(a ...string) string {
		cmd := exec.Command("git", a...)
		cmd.Dir = ws
		b, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatal(e, string(b))
		}
		return strings.TrimSpace(string(b))
	}
	git("init")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.org")
	for _, p := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(ws, p), []byte(p), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "b")
	r := tools.NewRegistry()
	RegisterGitAndPlan(r, Options{Workspace: ws})
	tool, _ := r.Get("git_commit")
	if _, err := tool.Execute(t.Context(), map[string]any{"paths": []any{"a"}, "message": "test"}); err != nil {
		t.Fatal(err)
	}
	if got := git("ls-tree", "--name-only", "HEAD"); got != "a" {
		t.Errorf("committed %q", got)
	}
}

func TestGitDiffHardening(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	ws := t.TempDir()
	git := func(a ...string) string {
		cmd := exec.Command("git", a...)
		cmd.Dir = ws
		b, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatal(e, string(b))
		}
		return strings.TrimSpace(string(b))
	}
	git("init")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.org")
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "a.txt")
	git("commit", "-m", "one")
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("two\n"), 0600); err != nil {
		t.Fatal(err)
	}

	r := tools.NewRegistry()
	RegisterGitAndPlan(r, Options{Workspace: ws})
	diff, _ := r.Get("git_diff")
	out, err := diff.Execute(t.Context(), map[string]any{"path": "a.txt"})
	if err != nil || !strings.Contains(out, "+two") {
		t.Fatalf("unstaged diff = %q, %v", out, err)
	}
	if _, err := diff.Execute(t.Context(), map[string]any{"path": "--output=evil"}); err == nil {
		t.Fatal("option-like diff path must be rejected")
	}
	git("add", "a.txt")
	out, err = diff.Execute(t.Context(), map[string]any{"staged": true})
	if err != nil || !strings.Contains(out, "+two") {
		t.Fatalf("staged diff = %q, %v", out, err)
	}
}

func TestBackgroundJobScope(t *testing.T) {
	mgr := NewShellManager()
	defer mgr.CloseAll()
	r := tools.NewRegistry()
	RegisterShell(r, t.TempDir(), nil, mgr)
	shell, _ := r.Get("run_command")
	owner := tools.WithScope(t.Context(), "owner", nil)
	msg, err := shell.Execute(owner, map[string]any{"command": "echo hello", "background": true})
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"job_id": strings.TrimPrefix(msg, "Started background job ")}
	for _, name := range []string{"bash_output", "kill_shell"} {
		tool, _ := r.Get(name)
		if _, err := tool.Execute(tools.WithScope(t.Context(), "other", nil), args); err == nil {
			t.Error("wrong owner", name)
		}
	}
	output, _ := r.Get("bash_output")
	if _, err := output.Execute(owner, args); err != nil {
		t.Fatal(err)
	}
}
