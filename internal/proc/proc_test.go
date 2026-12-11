package proc

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GORU_PROC_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, arg := range args {
		if arg == "--" && i+1 < len(args) {
			args = args[i+1:]
			break
		}
	}
	if len(args) == 0 {
		os.Exit(2)
	}
	switch args[0] {
	case "echo":
		fmt.Println("helper-ok")
		os.Exit(0)
	case "sleep":
		fmt.Println("ready")
		time.Sleep(30 * time.Second)
		os.Exit(0)
	default:
		os.Exit(3)
	}
}

func helperCmd(ctx context.Context, mode string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess", "--", mode)
	cmd.Env = append(os.Environ(), "GORU_PROC_HELPER=1")
	return cmd
}

func TestProcConfigureGroupExit(t *testing.T) {
	cmd := helperCmd(t.Context(), "echo")
	ConfigureGroup(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("expected clean exit, got err=%v output=%q", err, string(out))
	}
	if !strings.Contains(string(out), "helper-ok") {
		t.Fatalf("unexpected helper output: %q", string(out))
	}
}

func TestProcConfigureGroupTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()

	cmd := helperCmd(ctx, "sleep")
	ConfigureGroup(cmd)
	start := time.Now()
	err := cmd.Run()
	if err == nil {
		t.Fatalf("expected timeout error, got nil")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("process took too long to terminate on timeout: %v", elapsed)
	}
}

func TestProcKillGroup(t *testing.T) {
	cmd := helperCmd(t.Context(), "sleep")
	ConfigureGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start: %v", err)
	}
	if err := KillGroup(cmd); err != nil {
		t.Fatalf("KillGroup: %v", err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatalf("expected non-nil error after KillGroup")
	}
	// Nil safety check.
	if err := KillGroup(nil); err != nil {
		t.Fatalf("KillGroup(nil) returned error: %v", err)
	}
}
