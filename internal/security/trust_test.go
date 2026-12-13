package security

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTrustWorkspaceRoundTrip(t *testing.T) {
	t.Setenv("GORU_CONFIG_DIR", t.TempDir())
	ws := t.TempDir()
	if IsWorkspaceTrusted(ws) {
		t.Fatal("workspace unexpectedly trusted")
	}
	if err := TrustWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	if !IsWorkspaceTrusted(ws) {
		t.Fatal("workspace not trusted")
	}
	path := filepath.Join(os.Getenv("GORU_CONFIG_DIR"), "trust.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("trust.json is not a regular file: %v", info.Mode())
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("trust.json mode = %o, want 0600", info.Mode().Perm())
	}
	if err := UntrustWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	if IsWorkspaceTrusted(ws) {
		t.Fatal("workspace still trusted")
	}
}
