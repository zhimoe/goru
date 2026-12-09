package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"

	"github.com/zhimoe/aglet/internal/textutil"
)

func TestResolvePath(t *testing.T) {
	dir := t.TempDir()
	got, err := resolvePath(dir, "a/b.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, dir) {
		t.Fatalf("path %q not under %q", got, dir)
	}
	if _, err := resolvePath(dir, "../escape"); err == nil {
		t.Fatal("expected escape error")
	}
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if _, err := resolvePath(dir, secret); err == nil {
		t.Fatal("expected absolute-outside error")
	}
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(secret, link); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}
	if _, err := resolvePath(dir, "link.txt"); err == nil {
		t.Fatal("expected symlink escape error")
	}
}

func TestTruncateUTF8(t *testing.T) {
	s := strings.Repeat("你好", 100)
	out, cut := textutil.Bytes(s, 10, textutil.Truncation)
	if !cut {
		t.Fatal("expected truncation")
	}
	if !strings.HasPrefix(s, strings.TrimSuffix(out, "\n...[truncated]")) {
		t.Fatalf("bad truncation: %q", out)
	}
}

func TestLimitedBuffer(t *testing.T) {
	b := &limitedBuffer{limit: 5}
	n, err := b.Write([]byte("abcdef"))
	if err != nil || n != 6 {
		t.Fatalf("write = %d, %v", n, err)
	}
	if b.String() != "abcde" || !b.truncated {
		t.Fatalf("buf = %q truncated=%v", b.String(), b.truncated)
	}
}

func TestWalkGrep(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello foo\nbar"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.md"), []byte("foo again"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := walkGrep(t.Context(), dir, dir, grepArgs{Pattern: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != 2 || !strings.Contains(res.Matches, "a.txt:1") || !strings.Contains(res.Matches, "b.md:1") {
		t.Fatalf("result = %#v", res)
	}
	res, err = walkGrep(t.Context(), dir, dir, grepArgs{Pattern: "foo", Glob: "**/*.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != 1 || !strings.Contains(res.Matches, "a.txt") {
		t.Fatalf("glob result = %#v", res)
	}
}

func TestFileTargetDetectsApprovalRace(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "file.txt")
	if err := os.WriteFile(path, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	target, err := openFileTarget(root, "file.txt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = target.root.Close() })
	if err := os.WriteFile(path, []byte("changed while pending"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := target.write(t.Context(), "previewed change"); err == nil {
		t.Fatal("applied a diff based on stale content")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "changed while pending" {
		t.Fatalf("file = %q, %v", got, err)
	}
}

func TestGrepOutputLimit(t *testing.T) {
	out := newGrepOutput()
	_, _ = out.Write([]byte(strings.Repeat("x:1:match\n", maxGrepMatches+5)))
	res := out.result()
	if !res.Truncated || res.Count != maxGrepMatches || strings.Count(res.Matches, "\n") != maxGrepMatches-1 {
		t.Fatalf("unexpected grep result, matches=%d truncated=%v", res.Count, res.Truncated)
	}
}

func TestFileEditMoveAndDelete(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "original.txt")
	if err := os.WriteFile(path, []byte("a\r\nb\r\nc\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deps := Deps{Workspace: root}
	ctx := &workspaceToolContext{adkagent.NewStrictContextMock(t.Context())}
	run := func(builder func(Deps) (tool.Tool, error), args map[string]any) {
		t.Helper()
		current, err := builder(deps)
		if err != nil {
			t.Fatal(err)
		}
		_, err = current.(interface {
			Run(adkagent.Context, any) (map[string]any, error)
		}).Run(ctx, args)
		if err != nil {
			t.Fatal(err)
		}
	}
	run(newEditFileTool, map[string]any{"path": "original.txt", "old_string": "a\nb", "new_string": "新\n文本"})
	run(newMoveFileTool, map[string]any{"source": "original.txt", "destination": "nested/edited.txt"})
	dest := filepath.Join(root, "nested", "edited.txt")
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "新\r\n文本\r\nc\r\n" {
		t.Fatalf("edited file = %q, %v", got, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source still exists: %v", err)
	}
	run(newDeleteFileTool, map[string]any{"path": "nested/edited.txt"})
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination still exists: %v", err)
	}
}

type workspaceToolContext struct{ adkagent.StrictContextMock }

func (*workspaceToolContext) AgentName() string { return "test" }

func (*workspaceToolContext) ToolConfirmation() *toolconfirmation.ToolConfirmation { return nil }

func TestLargeMoveSnapshot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "large"), make([]byte, maxEditBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if target, err := openFileTarget(dir, "large"); err == nil {
		target.root.Close()
		t.Fatal("accepted oversized edit")
	}
	target, err := openTarget(dir, "large", true)
	if err != nil {
		t.Fatal(err)
	}
	defer target.root.Close()
	if len(target.data) != 32 || target.verify() != nil {
		t.Fatal("invalid digest snapshot")
	}
}

func TestWalkGrepReportsUnreadableInput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "too-large.txt")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", maxGrepFile+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	args := grepArgs{Pattern: "x"}
	if _, err := walkGrep(t.Context(), dir, path, args); err == nil {
		t.Fatal("explicit file search silently omitted the file")
	}
	res, err := walkGrep(t.Context(), dir, dir, args)
	if err != nil || res.Skipped != 1 || res.Count != 0 {
		t.Fatalf("directory search = %+v, error = %v", res, err)
	}
}
