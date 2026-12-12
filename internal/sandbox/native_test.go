package sandbox

import (
	"github.com/zhimoe/goru/internal/config"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNativeBoundary(t *testing.T) {
	ws := t.TempDir()
	s := New(ws, config.SandboxConfig{Mode: "workspace-write", Require: true})
	if runtime.GOOS == "windows" {
		if _, err := s.Command(t.Context(), "cmd", "/c", "echo unsafe"); err == nil {
			t.Fatal("missing enforcement")
		}
		return
	}
	if !s.Detect().Available && os.Getenv("GORU_REQUIRE_NATIVE") == "" {
		t.Skip("backend unavailable")
	}
	outside := filepath.Join(t.TempDir(), "outside")
	run := func(script string, ok bool) {
		t.Helper()
		cmd, err := s.Command(t.Context(), "/bin/sh", "-c", script, "sh", outside)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Dir = ws
		if data, err := cmd.CombinedOutput(); (err == nil) != ok {
			t.Errorf("%s: %v %s", script, err, data)
		}
	}
	run("echo yes > inside", true)
	run("echo no > \"$1\"", false)
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatal("wrote outside workspace")
	}
	s.Cfg.Mode = "read-only"
	run("cat inside", true)
	run("echo no > inside", false)
}
