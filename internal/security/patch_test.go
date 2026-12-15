package security

import (
	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/protocol"
	"testing"
)

func TestBatchAndStdinPolicy(t *testing.T) {
	p := NewPolicyEngine(t.TempDir(), config.PermissionsConfig{Mode: "yolo", ProtectedPaths: []string{"private/**"}, Deny: []string{"run_command(blocked)"}})
	if d, _ := p.Evaluate("s", "apply_patch", protocol.RiskWrite, map[string]any{"patch": "--- a/example\n+++ b/example\n@@ -1 +1 @@\n-a\n+b\n--- /dev/null\n+++ b/private/new\n@@ -0,0 +1 @@\n+no\n"}); d != DecisionDeny {
		t.Fatal(d)
	}
	if d, _ := p.Evaluate("s", "write_stdin", protocol.RiskExec, map[string]any{"text": "blocked\n"}); d != DecisionDeny {
		t.Fatal(d)
	}
}
