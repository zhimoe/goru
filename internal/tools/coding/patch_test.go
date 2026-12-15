package coding

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhimoe/goru/internal/tools"
)

func TestUnifiedPatchBatch(t *testing.T) {
	dir := t.TempDir()
	reg := tools.NewRegistry()
	RegisterFilesystem(reg, Options{Workspace: dir})
	tool, _ := reg.Get("apply_patch")
	apply := func(p string) error { _, err := tool.Execute(t.Context(), map[string]any{"patch": p}); return err }
	const create = "--- /dev/null\n+++ b/new\n@@ -0,0 +1 @@\n+added\n"
	const change = "--- a/original\n+++ b/original\n@@ -1,2 +1,2 @@\n first\n-second\n+updated\n"
	if err := apply(create + change); err == nil {
		t.Fatal("missing target")
	}
	if _, err := os.Stat(filepath.Join(dir, "new")); !os.IsNotExist(err) {
		t.Fatal("partial write")
	}
	if err := os.WriteFile(filepath.Join(dir, "original"), []byte("first\nsecond\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := apply(create + change); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "original")); err != nil || string(data) != "first\nupdated\n" {
		t.Fatal(string(data), err)
	}
	if err := apply(change); err == nil {
		t.Fatal("stale context")
	}
	if err := apply("--- a/new\n+++ /dev/null\n@@ -1 +0,0 @@\n-added\n"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"--- /dev/null\n+++ b/../outside\n@@ -0,0 +1 @@\n+bad\n", create + create, create + "garbage\n"} {
		if err := apply(bad); err == nil {
			t.Fatal(bad)
		}
	}
}
