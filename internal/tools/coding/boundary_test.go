package coding

import (
	"github.com/zhimoe/goru/internal/tools"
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
	t.Setenv("GORU_SERVE_TOKEN", "sentinel")
	if out, _ := shell.Execute(t.Context(), map[string]any{"command": "echo $GORU_SERVE_TOKEN"}); strings.Contains(out, "sentinel") {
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
