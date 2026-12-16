package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunBackgroundCommandPolicy(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt, err := New(t.Context(), Options{
		Workspace: ws, InMemoryStore: true, DisableMCP: true,
		// This fixture exercises approval decisions. TestNativeBoundary
		// separately checks fail-closed behavior on unsupported platforms.
		SandboxMode: "off", ApprovalMode: "auto", CustomProvider: &capturingProvider{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	// Reading a credential file stays approval-gated even in auto mode.
	if _, err := rt.RunBackgroundCommand(t.Context(), "s", "cat auth.json", false); !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("auto without approval = %v", err)
	}
	out, err := rt.RunBackgroundCommand(t.Context(), "s", "cat auth.json", true)
	if err != nil || !strings.Contains(out, "Started background job") {
		t.Fatalf("approved command = %q, %v", out, err)
	}
	if jobs := rt.Shells.ListJobs("s"); len(jobs) != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	if _, err := rt.RunBackgroundCommand(t.Context(), "s", "rm -rf /", true); err == nil {
		t.Fatal("dangerous command allowed")
	}

	if err := rt.Policy.SetSessionMode("plan-session", "plan"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RunBackgroundCommand(t.Context(), "plan-session", "echo hello", true); err == nil {
		t.Fatal("plan mode allowed background command")
	}
}
