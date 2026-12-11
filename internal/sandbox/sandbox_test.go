package sandbox

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/zhimoe/goru/internal/config"
)

func TestSandboxDetectAndWorkspaceWrite(t *testing.T) {
	ws := t.TempDir()
	sb := New(ws, config.SandboxConfig{
		Mode:      "workspace-write",
		NoNetwork: true,
	})
	st := sb.Detect()
	if runtime.GOOS == "darwin" && !st.Available {
		t.Fatalf("expected seatbelt available on darwin")
	}

	// Verify we can write inside workspace under sandbox.
	inside := filepath.Join(ws, "ok.txt")
	cmd, err := sb.Command(t.Context(), "sh", "-c", "echo hi > "+inside)
	if err != nil {
		t.Fatalf("Command: %v", err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sandboxed write inside workspace failed: %v (%s)", err, string(out))
	}
	if _, err := os.Stat(inside); err != nil {
		t.Fatalf("expected %s to exist: %v", inside, err)
	}
}
