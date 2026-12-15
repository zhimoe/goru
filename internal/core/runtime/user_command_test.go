package runtime

import (
	"errors"
	"strings"
	"testing"
)

func TestRunBackgroundCommandPolicy(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	rt, err := New(t.Context(), Options{
		Workspace: t.TempDir(), InMemoryStore: true, DisableMCP: true,
		// This fixture exercises approval decisions. TestNativeBoundary
		// separately checks fail-closed behavior on unsupported platforms.
		SandboxMode: "off", ApprovalMode: "ask", CustomProvider: &capturingProvider{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	if _, err := rt.RunBackgroundCommand(t.Context(), "s", "echo hello", false); !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("ask without approval = %v", err)
	}
	out, err := rt.RunBackgroundCommand(t.Context(), "s", "echo hello", true)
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
