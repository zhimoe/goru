package runtime

import (
	"errors"
	"os"
	"testing"
)

func TestArtifactPermissionsAfterRestart(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	opts := Options{Workspace: t.TempDir(), EnableFiles: true, DisableMCP: true, ApprovalMode: "auto"}
	ctx := t.Context()
	open := func() *Runtime {
		rt, err := New(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}
	rt := open()
	for _, id := range []string{"readonly", "invalid", "writer"} {
		if _, err := rt.EnsureSession(ctx, id, "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rt.SetSessionMode(ctx, "readonly", "plan"); err != nil {
		t.Fatal(err)
	}
	if err := rt.Store.UpdateSessionMode(ctx, rt.Config.Workspace, "invalid", "unknown"); err != nil {
		t.Fatal(err)
	}
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	rt = open()
	defer rt.Close()
	for _, id := range []string{"readonly", "invalid"} {
		if _, err := rt.Upload(ctx, id, "test.txt", []byte("data")); !errors.Is(err, os.ErrPermission) {
			t.Errorf("upload %s: %v", id, err)
		}
		if _, err := rt.RegisterInput(ctx, id, "inputs/test.txt", ""); !errors.Is(err, os.ErrPermission) {
			t.Errorf("register %s: %v", id, err)
		}
	}
	if _, err := rt.Upload(ctx, "writer", "test.txt", []byte("data")); err != nil {
		t.Fatal(err)
	}
}
