package instructions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestInstructionBudget(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "MOTE.md"), []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(strings.Repeat("界", 40000)), 0600); err != nil {
		t.Fatal(err)
	}
	got := LoadProjectInstructions(dir)
	if len(got) > 32<<10 || !utf8.ValidString(got) || !strings.Contains(got, "first") || !strings.Contains(got, "truncated") {
		t.Fatalf("bytes=%d valid=%v", len(got), utf8.ValidString(got))
	}
}
func TestInstructionOutsideRoot(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(file, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Skip(err)
	}
	if LoadProjectInstructions(dir) != "" {
		t.Fatal("read outside workspace")
	}
}
