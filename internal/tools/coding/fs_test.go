package coding

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhimoe/goru/internal/tools"
)

func TestWriteFileArgValidationAndBeforeImageErrors(t *testing.T) {
	ws := t.TempDir()
	reg := tools.NewRegistry()
	RegisterFilesystem(reg, Options{Workspace: ws})

	wf, ok := reg.Get("write_file")
	if !ok {
		t.Fatalf("write_file not registered")
	}

	target := filepath.Join(ws, "data.txt")
	if err := os.WriteFile(target, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Missing content must error and NOT truncate existing file.
	if _, err := wf.Execute(t.Context(), map[string]any{"path": "data.txt"}); err == nil {
		t.Fatalf("expected error for missing content")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "original" {
		t.Fatalf("existing file modified on missing content: %q", string(got))
	}

	// 2. Wrong type content must error and NOT truncate existing file.
	for _, bad := range []any{123, nil, map[string]any{"a": 1}, []string{"x"}} {
		if _, err := wf.Execute(t.Context(), map[string]any{"path": "data.txt", "content": bad}); err == nil {
			t.Fatalf("expected error for non-string content %T", bad)
		}
		got, _ := os.ReadFile(target)
		if string(got) != "original" {
			t.Fatalf("existing file modified on bad content %T: %q", bad, string(got))
		}
	}

	// 3. Unreadable before-image (e.g., target is a directory) must return I/O error.
	dirPath := filepath.Join(ws, "adir")
	if err := os.Mkdir(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := wf.Execute(t.Context(), map[string]any{"path": "adir", "content": "hi"}); err == nil {
		t.Fatalf("expected error when target is an existing directory")
	}

	// 4. Valid empty string clears the existing file.
	if _, err := wf.Execute(t.Context(), map[string]any{"path": "data.txt", "content": ""}); err != nil {
		t.Fatalf("expected empty string write to succeed, got %v", err)
	}
	got, _ = os.ReadFile(target)
	if string(got) != "" {
		t.Fatalf("expected empty file after writing empty string, got %q", string(got))
	}
}

func TestWorkspaceBoundary(t *testing.T) {
	ws, out := t.TempDir(), t.TempDir()
	other := filepath.Join(out, "other")
	if err := os.WriteFile(other, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "local"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	RegisterFilesystem(reg, Options{Workspace: ws})
	RegisterSearch(reg, ws)
	check := func(name string, args map[string]any) {
		t.Helper()
		tool, ok := reg.Get(name)
		if !ok {
			t.Fatal(name)
		}
		if _, err := tool.Execute(t.Context(), args); err == nil {
			t.Errorf("accepted %s %+v", name, args)
		}
	}
	for _, name := range []string{"read_file", "write_file", "edit_file", "delete_file", "list_dir", "glob", "grep"} {
		check(name, map[string]any{"path": other, "pattern": "original", "content": "bad", "target": "original", "replacement": "bad"})
	}
	check("move_file", map[string]any{"source": "local", "destination": other})
	check("move_file", map[string]any{"source": other, "destination": "local"})
	if err := os.Symlink(out, filepath.Join(ws, "link")); err == nil {
		check("write_file", map[string]any{"path": "link/other", "content": "bad"})
		check("grep", map[string]any{"path": "link", "pattern": "original"})
	}
	if data, err := os.ReadFile(other); err != nil || string(data) != "original" {
		t.Fatalf("outside changed: %q %v", data, err)
	}
}
