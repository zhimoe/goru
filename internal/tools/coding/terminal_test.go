//go:build unix

package coding

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/zhimoe/mote/internal/tools"
)

func TestTerminalRoundTrip(t *testing.T) {
	for _, tty := range []bool{false, true} {
		reg := tools.NewRegistry()
		mgr := NewShellManager()
		RegisterShell(reg, t.TempDir(), nil, mgr)
		ctx := tools.WithScope(t.Context(), "user", nil)
		run, _ := reg.Get("run_command")
		command := "read name; echo reply-$name"
		if tty {
			command = "test -t 0 && " + command
		}
		out, err := run.Execute(ctx, map[string]any{"command": command, "background": true, "interactive": true, "tty": tty})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(mgr.CloseAll)
		id := strings.TrimPrefix(out, "Started background job ")
		if err := mgr.WriteInput(ctx, "other", id, "bad\n", false); err == nil {
			t.Fatal("foreign stdin")
		}
		if err := mgr.WriteInput(ctx, "user", id, "hello\n", false); err != nil {
			t.Fatal(err)
		}
		mgr.background.Wait()
		result, info, err := mgr.JobOutput("user", id)
		if err != nil || info.Status != "done" || !strings.Contains(result, "reply-hello") {
			t.Fatal(tty, result, info, err)
		}
	}
}

func TestForegroundProgress(t *testing.T) {
	reg := tools.NewRegistry()
	RegisterShell(reg, t.TempDir(), nil, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	events := make(chan string, 8)
	ctx = tools.WithOutput(ctx, func(name, text string) { events <- name + ":" + text })
	run, _ := reg.Get("run_command")
	done := make(chan error, 1)
	go func() {
		_, err := run.Execute(ctx, map[string]any{"command": "echo hello; echo err >&2; sleep 15"})
		done <- err
	}()
	for range 2 {
		select {
		case ev := <-events:
			if ev != "stdout:hello\n" && ev != "stderr:err\n" {
				t.Fatal(ev)
			}
		case <-ctx.Done():
			t.Fatal("missing live output")
		}
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancellation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("descendant held pipes open")
	}
}

func TestPersistentTerminalAndClose(t *testing.T) {
	m := NewShellManager()
	m.maxOutputBytes = 256
	reg := tools.NewRegistry()
	RegisterShell(reg, t.TempDir(), nil, m)
	run, _ := reg.Get("run_command")
	ctx := tools.WithScope(t.Context(), "u", nil)
	result, err := run.Execute(ctx, map[string]any{"command": "sh -i", "background": true, "tty": true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.CloseAll()
	id := strings.TrimPrefix(result, "Started background job ")
	for _, line := range []string{"export VAL=42\n", "printf '%0500d' 0; echo result-$VAL\n"} {
		if err := m.WriteInput(ctx, "u", id, line, false); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		text, _, err := m.JobOutput("u", id)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, "result-42") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(text)
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.CloseAll()
	if _, _, err := m.JobOutput("u", id); err == nil {
		t.Fatal("stale job")
	}
}
