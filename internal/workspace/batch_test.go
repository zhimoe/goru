package workspace

import (
	"errors"
	"os"
	"testing"
)

func TestBatchRollback(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	old := Image{Exists: true, Mode: 0600, Data: []byte("original")}
	newImage := Image{Exists: true, Mode: 0600, Data: []byte("new")}
	if err := Replace(root, "a", old); err != nil {
		t.Fatal(err)
	}
	changes := []Change{{Path: "a", Before: old, After: newImage}, {Path: "b", After: newImage}}
	fail := errors.New("head update failed")
	if err := ApplyBatch(t.Context(), root, changes, func() error { return fail }); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	if a, err := Read(root, "a"); err != nil || !equalImage(a, old) {
		t.Fatal(a, err)
	}
	if b, err := Read(root, "b"); err != nil || b.Exists {
		t.Fatal(b, err)
	}
	if err := ApplyBatch(t.Context(), root, changes, func() error {
		if err := root.WriteFile("a", []byte("external"), 0600); err != nil {
			t.Fatal(err)
		}
		return fail
	}); !errors.Is(err, ErrRollback) {
		t.Fatal(err)
	}
	if a, err := Read(root, "a"); err != nil || string(a.Data) != "external" {
		t.Fatal(a, err)
	}
}
