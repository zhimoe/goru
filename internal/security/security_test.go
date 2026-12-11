package security

import (
	"strings"
	"testing"

	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/protocol"
)

func TestRedactor(t *testing.T) {
	r := NewRedactor("my-super-secret-token-12345")
	out, changed := r.RedactString("key=sk-ant-1234567890abcdef123456 and my-super-secret-token-12345 and Bearer abcdefghij123456")
	if !changed {
		t.Fatalf("expected redaction")
	}
	if strings.Contains(out, "sk-ant-") || strings.Contains(out, "my-super-secret-token") || strings.Contains(out, "abcdefghij123456") {
		t.Fatalf("secret leaked in redacted output: %q", out)
	}
	if !strings.Contains(out, "Bearer [REDACTED]") {
		t.Fatalf("expected Bearer prefix preserved, got %q", out)
	}
}

func TestPolicyEngine(t *testing.T) {
	ws := t.TempDir()
	pol := NewPolicyEngine(ws, config.PermissionsConfig{
		Mode:           "ask",
		Allow:          []string{"run_command(git status)"},
		Deny:           []string{"write_file(secrets/**)"},
		ProtectedPaths: []string{"~/.ssh/**", ".git/hooks/**"},
	})

	if d, _ := pol.Evaluate("s1", "read_file", protocol.RiskRead, map[string]any{"path": "a.go"}); d != DecisionAllow {
		t.Fatalf("expected read_file allow, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": "git status"}); d != DecisionAllow {
		t.Fatalf("expected git status allow, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": "git status && rm -rf foo"}); d != DecisionAsk {
		t.Fatalf("expected compound command ask, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": "git status $(whoami)"}); d != DecisionAsk {
		t.Fatalf("expected subshell ask, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": "rm -rf /"}); d != DecisionDeny {
		t.Fatalf("expected dangerous command deny, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "write_file", protocol.RiskWrite, map[string]any{"path": "secrets/prod.env"}); d != DecisionDeny {
		t.Fatalf("expected deny rule match, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "write_file", protocol.RiskWrite, map[string]any{"path": ".git/hooks/pre-commit"}); d != DecisionDeny {
		t.Fatalf("expected protected path deny, got %s", d)
	}
}

func TestPolicySessionGrantIsolation(t *testing.T) {
	pol := NewPolicyEngine(t.TempDir(), config.PermissionsConfig{Mode: "ask"})

	// Empty session ID must never be cached.
	pol.GrantSession("", "write_file")
	pol.GrantSession("   ", "write_file")
	if d, _ := pol.Evaluate("", "write_file", protocol.RiskWrite, map[string]any{"path": "a.txt"}); d != DecisionAsk {
		t.Fatalf("expected empty session not granted, got %s", d)
	}

	// Granting session A allows A, but session B still requires approval.
	pol.GrantSession("sess-a", "write_file")
	if d, _ := pol.Evaluate("sess-a", "write_file", protocol.RiskWrite, map[string]any{"path": "a.txt"}); d != DecisionAllow {
		t.Fatalf("expected sess-a granted, got %s", d)
	}
	if d, _ := pol.Evaluate("sess-b", "write_file", protocol.RiskWrite, map[string]any{"path": "a.txt"}); d != DecisionAsk {
		t.Fatalf("expected sess-b still ask, got %s", d)
	}
}

func TestPolicyReadOnlyPrecedence(t *testing.T) {
	pol := NewPolicyEngine(t.TempDir(), config.PermissionsConfig{
		Mode:  "read-only",
		Allow: []string{"write_file", "run_command"},
		Ask:   []string{"edit_file"},
		Deny:  []string{"read_file(secrets/**)"},
	})

	if d, _ := pol.Evaluate("s1", "write_file", protocol.RiskWrite, map[string]any{"path": "a.txt"}); d != DecisionDeny {
		t.Fatalf("expected write_file denied in read-only mode even with allow rule, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": "echo hi"}); d != DecisionDeny {
		t.Fatalf("expected run_command denied in read-only mode even with allow rule, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "edit_file", protocol.RiskWrite, map[string]any{"path": "a.txt"}); d != DecisionDeny {
		t.Fatalf("expected edit_file denied in read-only mode even with ask rule, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "read_file", protocol.RiskRead, map[string]any{"path": "secrets/k.txt"}); d != DecisionDeny {
		t.Fatalf("expected explicit deny rule on read_file to still apply, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "read_file", protocol.RiskRead, map[string]any{"path": "a.txt"}); d != DecisionAllow {
		t.Fatalf("expected normal read_file allowed in read-only mode, got %s", d)
	}
}
