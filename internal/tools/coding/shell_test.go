package coding

import (
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/zhimoe/goru/internal/tools"
)

func TestRunCommandStructuredExitStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh")
	}
	ws := t.TempDir()
	reg := tools.NewRegistry()
	mgr := NewShellManager()
	t.Cleanup(mgr.CloseAll)
	RegisterShell(reg, ws, nil, mgr)

	rc, ok := reg.Get("run_command")
	if !ok {
		t.Fatalf("run_command not registered")
	}

	// 1. Success.
	out, err := rc.Execute(t.Context(), map[string]any{"command": "echo hello"})
	if err != nil {
		t.Fatalf("expected success, got err=%v", err)
	}
	if !strings.Contains(out, "hello") {
		t.Fatalf("unexpected output: %q", out)
	}

	// 2. Non-zero exit returns *CommandError with exit code and output.
	_, err = rc.Execute(t.Context(), map[string]any{"command": "echo oops && exit 7"})
	if err == nil {
		t.Fatalf("expected error on non-zero exit")
	}
	cmdErr, ok := errors.AsType[*CommandError](err)
	if !ok {
		t.Fatalf("expected *CommandError, got %T: %v", err, err)
	}
	if cmdErr.Status != "exit_error" || cmdErr.ExitCode != 7 {
		t.Fatalf("unexpected CommandError status=%q exit_code=%d", cmdErr.Status, cmdErr.ExitCode)
	}
	if !strings.Contains(cmdErr.Output, "oops") || !strings.Contains(cmdErr.Error(), "exit_code=7") {
		t.Fatalf("expected output and exit code in error: %q", cmdErr.Error())
	}

	// 3. Timeout returns *CommandError with status=timeout.
	_, err = rc.Execute(t.Context(), map[string]any{"command": "sleep 5", "timeout_sec": 1})
	if err == nil {
		t.Fatalf("expected timeout error")
	}
	cmdErr, ok = errors.AsType[*CommandError](err)
	if !ok {
		t.Fatalf("expected *CommandError on timeout, got %T: %v", err, err)
	}
	if cmdErr.Status != "timeout" {
		t.Fatalf("expected status=timeout, got %q", cmdErr.Status)
	}
}
