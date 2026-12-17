package security

import (
	"path/filepath"
	"testing"

	"github.com/zhimoe/mote/internal/config"
	"github.com/zhimoe/mote/internal/protocol"
)

func TestEvaluateModeProvenance(t *testing.T) {
	ws := t.TempDir()
	protected := filepath.Join(t.TempDir(), "protected.txt")
	pol := NewPolicyEngine(ws, config.PermissionsConfig{
		Mode:           "auto",
		ProtectedPaths: []string{protected},
		Deny:           []string{"write_file(denied/*)"},
		Ask:            []string{"write_file(asked.txt)"},
	})
	cases := []struct {
		name     string
		mode     string
		tool     string
		risk     string
		args     map[string]any
		decision Decision
		stage    string
		rule     string
	}{
		{"protected path", "auto", "write_file", protocol.RiskWrite, map[string]any{"path": protected}, DecisionDeny, "protected_path", ""},
		{"dangerous command", "auto", "run_command", protocol.RiskExec, map[string]any{"command": "rm -rf /"}, DecisionDeny, "dangerous_command", ""},
		{"deny rule", "auto", "write_file", protocol.RiskWrite, map[string]any{"path": filepath.Join(ws, "denied", "x.txt")}, DecisionDeny, "deny_rule", "write_file(denied/*)"},
		{"plan boundary", "plan", "write_file", protocol.RiskWrite, map[string]any{"path": filepath.Join(ws, "ok.txt")}, DecisionDeny, "plan_boundary", ""},
		{"ask rule", "auto", "write_file", protocol.RiskWrite, map[string]any{"path": filepath.Join(ws, "asked.txt")}, DecisionAsk, "ask_rule", "write_file(asked.txt)"},
		{"sensitive path", "auto", "write_file", protocol.RiskWrite, map[string]any{"path": filepath.Join(ws, ".env")}, DecisionAsk, "sensitive_path", ""},
		{"destructive command", "auto", "run_command", protocol.RiskExec, map[string]any{"command": "git reset --hard"}, DecisionAsk, "destructive_command", ""},
		{"mode default", "auto", "read_file", protocol.RiskRead, map[string]any{"path": filepath.Join(ws, "ok.txt")}, DecisionAllow, "mode_default", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, reason, prov := pol.EvaluateModeDetailed(tc.mode, "s", tc.tool, tc.risk, tc.args, false)
			if decision != tc.decision || prov.Stage != tc.stage || reason == "" {
				t.Fatalf("got decision=%s stage=%q reason=%q, want %s %s", decision, prov.Stage, reason, tc.decision, tc.stage)
			}
			if tc.rule != "" && prov.Rule != tc.rule {
				t.Fatalf("rule = %q, want %q", prov.Rule, tc.rule)
			}
		})
	}
	// The legacy wrapper keeps the same decision/reason pair.
	d, r, _ := pol.EvaluateModeDetailed("auto", "s", "read_file", protocol.RiskRead, map[string]any{"path": filepath.Join(ws, "ok.txt")}, false)
	if d2, r2 := pol.EvaluateMode("auto", "s", "read_file", protocol.RiskRead, map[string]any{"path": filepath.Join(ws, "ok.txt")}, false); d2 != d || r2 != r {
		t.Fatalf("wrapper mismatch: %s/%s vs %s/%s", d, r, d2, r2)
	}
}
