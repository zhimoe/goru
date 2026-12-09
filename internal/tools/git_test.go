package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRunGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	ctx := t.Context()
	steps := [][]string{
		{"init"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
	}
	for _, args := range steps {
		if _, err := runGit(ctx, dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, dir, "add", "a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, dir, "commit", "-m", "initial"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, err := runGit(ctx, dir, "status", "--short")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status.Output, "a.txt") {
		t.Fatalf("status = %q", status.Output)
	}
	diff, err := runGit(ctx, dir, "diff", "--no-color")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff.Output, "+two") {
		t.Fatalf("diff = %q", diff.Output)
	}
	log, err := runGit(ctx, dir, "log", "--oneline", "-n", "5")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.Output, "initial") {
		t.Fatalf("log = %q", log.Output)
	}

	if err := os.WriteFile(path, []byte(strings.Repeat("界", maxGitBytes)), 0o644); err != nil {
		t.Fatal(err)
	}
	bounded, err := GitDiff(ctx, dir, "HEAD", "a.txt", false)
	if err != nil || !bounded.Truncated || !utf8.ValidString(bounded.Output) {
		t.Fatalf("diff output bytes=%d truncated=%t err=%v", len(bounded.Output), bounded.Truncated, err)
	}

	notRepo := t.TempDir()
	if _, err := runGit(ctx, notRepo, "status"); err == nil {
		t.Fatal("expected error outside a git repo")
	}
}

func TestGitDiffRejectsInvalidBaseAndOutsidePath(t *testing.T) {
	root := t.TempDir()
	for _, input := range []struct{ base, path string }{
		{base: "--unexpected-option"},
		{path: "../outside"},
	} {
		if _, err := GitDiff(t.Context(), root, input.base, input.path, false); err == nil {
			t.Fatalf("GitDiff accepted %+v", input)
		}
	}
}

func TestGitWorkingTreeDiff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if _, err := runGit(t.Context(), dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(staged, unstaged bool) {
		t.Helper()
		diff, err := GitWorkingTreeDiff(t.Context(), dir)
		if err != nil || strings.Contains(diff.Output, "+index") != staged ||
			strings.Contains(diff.Output, "+worktree") != unstaged {
			t.Fatalf("staged=%v unstaged=%v, got %+v, %v", staged, unstaged, diff, err)
		}
		if !staged && !unstaged && diff.Output != "" {
			t.Fatalf("clean diff = %q", diff.Output)
		}
	}
	git("init")
	check(false, false)
	write("index\n")
	git("add", "file.txt")
	check(true, false)
	write("index\nworktree\n")
	check(true, true)
	git("-c", "user.email=test@example.com", "-c", "user.name=Test", "commit", "-m", "initial")
	check(false, true)
}
