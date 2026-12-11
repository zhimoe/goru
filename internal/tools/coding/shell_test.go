package coding

import (
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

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

func TestShellBoundedOutputBgTimeoutAndRetention(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh")
	}
	ws := t.TempDir()
	reg := tools.NewRegistry()
	mgr := NewShellManager()
	mgr.maxOutputBytes = 128
	mgr.maxRetained = 3
	t.Cleanup(mgr.CloseAll)
	RegisterShell(reg, ws, nil, mgr)

	rc, _ := reg.Get("run_command")
	bo, _ := reg.Get("bash_output")

	// 1. Foreground output exceeding cap is truncated.
	out, err := rc.Execute(t.Context(), map[string]any{"command": "head -c 512 /dev/zero | tr '\\0' 'A'"})
	if err != nil {
		t.Fatalf("bounded output command failed: %v", err)
	}
	if !strings.Contains(out, "[output truncated:") {
		t.Fatalf("expected truncation marker, got %q", out)
	}

	// 2. Background job obeys timeout_sec and terminates.
	res, err := rc.Execute(t.Context(), map[string]any{"command": "sleep 10", "background": true, "timeout_sec": 1})
	if err != nil {
		t.Fatalf("start bg job: %v", err)
	}
	jobID := strings.TrimPrefix(res, "Started background job ")
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		statusOut, err := bo.Execute(t.Context(), map[string]any{"job_id": jobID})
		if err == nil && strings.Contains(statusOut, "[timed_out]") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	statusOut, err := bo.Execute(t.Context(), map[string]any{"job_id": jobID})
	if err != nil || !strings.Contains(statusOut, "[timed_out]") {
		t.Fatalf("expected bg job to time out, got status=%q err=%v", statusOut, err)
	}

	// 3. Completing more jobs than maxRetained evicts old finished jobs and bounds retained bytes.
	for range 6 {
		if _, err := rc.Execute(t.Context(), map[string]any{
			"command":    "head -c 512 /dev/zero | tr '\\0' 'B'",
			"background": true,
		}); err != nil {
			t.Fatalf("start bg job: %v", err)
		}
	}
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mgr.mu.Lock()
		n := len(mgr.jobs)
		allDone := true
		totalBytes := 0
		for _, j := range mgr.jobs {
			j.mu.Lock()
			if !j.done {
				allDone = false
			}
			totalBytes += j.buf.Len()
			j.mu.Unlock()
		}
		mgr.mu.Unlock()
		if allDone && n <= mgr.maxRetained && totalBytes <= mgr.maxRetained*mgr.maxOutputBytes {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	mgr.mu.Lock()
	n := len(mgr.jobs)
	mgr.mu.Unlock()
	t.Fatalf("expected retained jobs <= %d, got %d", mgr.maxRetained, n)
}
