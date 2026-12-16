package security

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/config"
	"github.com/zhimoe/mote/internal/protocol"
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
		Mode:           "auto",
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
	if d, _ := pol.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": "git status && rm -rf foo"}); d != DecisionAllow {
		t.Fatalf("expected ordinary compound command allow in auto, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": "git reset --hard"}); d != DecisionAsk {
		t.Fatalf("expected destructive command ask in auto, got %s", d)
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

func TestPolicyDevToolchainApproval(t *testing.T) {
	ws := t.TempDir()
	yoloPolicy := NewPolicyEngine(ws, config.PermissionsConfig{Mode: "yolo"})
	for _, command := range []string{
		"go test ./...", "go test ./... -v 2>&1", "go vet ./...", "gofmt -l . 2>/dev/null",
		"python3 -m unittest -v 2>&1", "node --test 2>&1", "cargo test",
		"node --version", "python3 --version", "git --version", "cargo --version",
		"python3 -c 'pass'", "sh -c 'true'", "node script.js",
		"git status && go test ./...", "go test ./... | tail -5",
		"go test ./... > out.txt", "go run ./cmd",
	} {
		if d, reason := yoloPolicy.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": command}); d != DecisionAllow {
			t.Fatalf("yolo blocked %q: %s (%s)", command, d, reason)
		}
	}
	// Catastrophic commands remain hard-denied in yolo.
	for _, command := range []string{"rm -r -f /", "rm -rf ~"} {
		if d, _ := yoloPolicy.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": command}); d != DecisionDeny {
			t.Fatalf("yolo should deny %q, got %s", command, d)
		}
	}
	if d, _ := yoloPolicy.Evaluate("s1", "browser", protocol.RiskExec, map[string]any{"action": "eval"}); d != DecisionAsk {
		t.Fatalf("browser eval should require review, got %s", d)
	}
	if d, _ := yoloPolicy.Evaluate("s1", "browser", protocol.RiskExec, map[string]any{"action": "download", "ref": "@e1"}); d != DecisionAsk {
		t.Fatalf("browser download should require review, got %s", d)
	}
	if d, _ := yoloPolicy.Evaluate("s1", "browser", protocol.RiskExec, map[string]any{"action": "click", "ref": "@e1"}); d != DecisionAllow {
		t.Fatalf("browser click in yolo = %s", d)
	}

	autoPolicy := NewPolicyEngine(ws, config.PermissionsConfig{Mode: "auto"})
	if d, _ := autoPolicy.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": "go test ./..."}); d != DecisionAllow {
		t.Fatalf("auto mode should allow go test, got %s", d)
	}

	explicitAsk := NewPolicyEngine(ws, config.PermissionsConfig{
		Mode: "yolo",
		Ask:  []string{"run_command(go test ./...)"},
	})
	if d, _ := explicitAsk.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": "go test ./..."}); d != DecisionAsk {
		t.Fatalf("explicit ask rule must win in yolo, got %s", d)
	}
}

func TestPolicySessionGrantIsolation(t *testing.T) {
	ws, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "a.txt")
	other := filepath.Join(outside, "b.txt")
	for _, p := range []string{target, other} {
		if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pol := NewPolicyEngine(ws, config.PermissionsConfig{Mode: "auto"})
	args := map[string]any{"path": target, "content": "x"}

	// Empty session ID must never be cached.
	pol.GrantSession("", "write_file", args)
	pol.GrantSession("   ", "write_file", args)
	if d, _ := pol.Evaluate("", "write_file", protocol.RiskWrite, args); d != DecisionAsk {
		t.Fatalf("expected empty session not granted, got %s", d)
	}

	// Granting session A allows A, but session B still requires approval.
	pol.GrantSession("sess-a", "write_file", args)
	if d, _ := pol.Evaluate("sess-a", "write_file", protocol.RiskWrite, args); d != DecisionAllow {
		t.Fatalf("expected sess-a granted, got %s", d)
	}
	if d, _ := pol.Evaluate("sess-a", "write_file", protocol.RiskWrite, map[string]any{"path": other, "content": "x"}); d != DecisionAsk {
		t.Fatal("grant leaked")
	}
	if d, _ := pol.Evaluate("sess-b", "write_file", protocol.RiskWrite, args); d != DecisionAsk {
		t.Fatalf("expected sess-b still ask, got %s", d)
	}
}

func TestPolicyReadOnlyPrecedence(t *testing.T) {
	pol := NewPolicyEngine(t.TempDir(), config.PermissionsConfig{
		Mode:  "plan",
		Allow: []string{"write_file", "run_command"},
		Ask:   []string{"edit_file"},
		Deny:  []string{"read_file(secrets/**)"},
	})

	if d, _ := pol.Evaluate("s1", "write_file", protocol.RiskWrite, map[string]any{"path": "a.txt"}); d != DecisionDeny {
		t.Fatalf("expected write_file denied in plan mode even with allow rule, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "run_command", protocol.RiskExec, map[string]any{"command": "echo hi"}); d != DecisionDeny {
		t.Fatalf("expected run_command denied in plan mode even with allow rule, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "edit_file", protocol.RiskWrite, map[string]any{"path": "a.txt"}); d != DecisionDeny {
		t.Fatalf("expected edit_file denied in plan mode even with ask rule, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "read_file", protocol.RiskRead, map[string]any{"path": "secrets/k.txt"}); d != DecisionDeny {
		t.Fatalf("expected explicit deny rule on read_file to still apply, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "read_file", protocol.RiskRead, map[string]any{"path": "a.txt"}); d != DecisionAllow {
		t.Fatalf("expected normal read_file allowed in plan mode, got %s", d)
	}
}

func TestPolicyMoveAndSymlinkBoundaries(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()

	// Create a protected directory inside workspace and a symlink to it.
	hooksDir := filepath.Join(ws, ".git", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(hooksDir, filepath.Join(ws, "link_hooks")); err != nil {
		t.Fatal(err)
	}
	// Create a symlink escaping the workspace.
	if err := os.Symlink(outside, filepath.Join(ws, "link_outside")); err != nil {
		t.Fatal(err)
	}
	// Existing files outside the workspace: auto mode still requires approval.
	if err := os.WriteFile(filepath.Join(outside, "escape.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "a.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	pol := NewPolicyEngine(ws, config.PermissionsConfig{
		Mode:           "auto",
		ProtectedPaths: []string{".git/hooks/**"},
	})

	// Protected source in move_file must be denied.
	if d, _ := pol.Evaluate("s1", "move_file", protocol.RiskWrite, map[string]any{
		"source":      ".git/hooks/pre-commit",
		"destination": "safe.txt",
	}); d != DecisionDeny {
		t.Fatalf("expected move from protected source denied, got %s", d)
	}

	// Protected destination in move_file must be denied.
	if d, _ := pol.Evaluate("s1", "move_file", protocol.RiskWrite, map[string]any{
		"source":      "safe.txt",
		"destination": ".git/hooks/pre-commit",
	}); d != DecisionDeny {
		t.Fatalf("expected move to protected destination denied, got %s", d)
	}

	// Symlink to protected path must be denied even for non-existent child.
	if d, _ := pol.Evaluate("s1", "write_file", protocol.RiskWrite, map[string]any{
		"path": "link_hooks/post-checkout",
	}); d != DecisionDeny {
		t.Fatalf("expected write through symlink to protected dir denied, got %s", d)
	}

	// Symlink escaping workspace must not be auto-allowed in auto mode.
	if d, _ := pol.Evaluate("s1", "write_file", protocol.RiskWrite, map[string]any{
		"path": "link_outside/escape.txt",
	}); d != DecisionAsk {
		t.Fatalf("expected write through symlink outside workspace to ask, got %s", d)
	}
	if d, _ := pol.Evaluate("s1", "move_file", protocol.RiskWrite, map[string]any{
		"source":      "link_outside/a.txt",
		"destination": "inside.txt",
	}); d != DecisionAsk {
		t.Fatalf("expected move from symlink outside workspace to ask, got %s", d)
	}

	// Normal move inside workspace succeeds in auto mode.
	if d, _ := pol.Evaluate("s1", "move_file", protocol.RiskWrite, map[string]any{
		"source":      "a.txt",
		"destination": "sub/b.txt",
	}); d != DecisionAllow {
		t.Fatalf("expected normal workspace move allowed in auto, got %s", d)
	}
}

func TestShellDenyBoundaries(t *testing.T) {
	for _, mode := range []string{"auto", "yolo"} {
		p := NewPolicyEngine(t.TempDir(), config.PermissionsConfig{Mode: mode, Allow: []string{"run_command(ls )"}})
		for _, cmd := range []string{
			"rm -r -f /", "rm -f -r /", "rm --recursive --force /", "echo ok && rm -r -f /",
			`rd /s /q C:\`, `del /f /s /q C:\*`, `Remove-Item -Recurse -Force C:\`, "diskpart",
		} {
			if d, _ := p.Evaluate("s", "run_command", protocol.RiskExec, map[string]any{"command": cmd}); d != DecisionDeny {
				t.Errorf("%s expected DecisionDeny for %q, got %s", mode, cmd, d)
			}
		}
	}
	yolo := NewPolicyEngine(t.TempDir(), config.PermissionsConfig{Mode: "yolo"})
	for _, cmd := range []string{
		"python3 -V", "cargo -V", "py -m pytest", "go test ./... 2>NUL",
		"ls & echo x", "ls > x", "ls <(echo x)", "python3 -c 'pass'", "sh -c 'true'",
	} {
		if d, reason := yolo.Evaluate("s", "run_command", protocol.RiskExec, map[string]any{"command": cmd}); d != DecisionAllow {
			t.Errorf("expected yolo allow for %q, got %s (%s)", cmd, d, reason)
		}
	}
}
