package permissions

import (
	"context"
	"testing"

	"github.com/zhimoe/aglet/internal/config"
)

type fakeApprover struct {
	decision Decision
	calls    int
}

func (f *fakeApprover) Approve(context.Context, ApprovalRequest) (Decision, error) {
	f.calls++
	return f.decision, nil
}

func req(tool string) ApprovalRequest { return ApprovalRequest{ToolName: tool} }

func TestPolicyPrecedenceAndSessionGrant(t *testing.T) {
	p := NewPolicy(config.PermissionsConfig{
		AutoApprove:     []string{"read_file", "read_*"},
		RequireApproval: []string{"write_file", "mcp_*"},
		Deny:            []string{"read_secret"},
	})
	ctx := context.Background()

	if err := p.Authorize(ctx, req("read_file"), nil); err != nil {
		t.Fatalf("auto read: %v", err)
	}
	if err := p.Authorize(ctx, req("read_dir"), nil); err != nil {
		t.Fatalf("pattern read: %v", err)
	}
	if err := p.Authorize(ctx, req("read_secret"), nil); err == nil {
		t.Fatal("expected deny")
	}
	if err := p.Authorize(ctx, req("write_file"), nil); err == nil {
		t.Fatal("expected approval error")
	}
	a := &fakeApprover{decision: DecisionAllowOnce}
	if err := p.Authorize(ctx, req("write_file"), a); err != nil {
		t.Fatal(err)
	}
	if a.calls != 1 {
		t.Fatalf("approver calls = %d", a.calls)
	}
	if err := p.Authorize(ctx, req("write_file"), a); err != nil {
		t.Fatal(err)
	}
	if a.calls != 2 {
		t.Fatalf("approver calls = %d", a.calls)
	}
	a2 := &fakeApprover{decision: DecisionAllowSession}
	if err := p.Authorize(ctx, req("edit_file"), a2); err != nil {
		t.Fatal(err)
	}
	if err := p.Authorize(ctx, req("edit_file"), nil); err != nil {
		t.Fatalf("session grant should survive: %v", err)
	}
	if err := p.Authorize(ctx, req("mcp_x_y"), nil); err == nil {
		t.Fatal("expected MCP approval error")
	}
	a3 := &fakeApprover{decision: DecisionDeny}
	if err := p.Authorize(ctx, req("run_command"), a3); err == nil {
		t.Fatal("expected rejection")
	}
}

func TestPhase3ReadOnlyTools(t *testing.T) {
	ro := NewPolicy(config.PermissionsConfig{}, config.ApprovalReadOnly)
	for _, tool := range []string{"task", "bash_output", "kill_shell"} {
		if err := ro.Authorize(context.Background(), req(tool), nil); err != nil {
			t.Fatalf("read-only should allow %s: %v", tool, err)
		}
	}
	auto := NewPolicy(config.PermissionsConfig{}, config.ApprovalAutoEdit)
	for _, tool := range []string{"task", "bash_output", "kill_shell"} {
		if err := auto.Authorize(context.Background(), req(tool), nil); err != nil {
			t.Fatalf("auto-edit should allow %s: %v", tool, err)
		}
	}
	for _, tool := range []string{"web_fetch", "web_search"} {
		if err := ro.Authorize(t.Context(), req(tool), nil); err == nil {
			t.Fatalf("read-only should prompt for %s without an explicit rule", tool)
		}
		if err := ro.Authorize(t.Context(), req(tool), AutoApprover{}); err != nil {
			t.Fatalf("read-only should allow an approved %s: %v", tool, err)
		}
	}
}

func TestApprovalModes(t *testing.T) {
	cfg := config.PermissionsConfig{
		AutoApprove:     []string{"read_file"},
		RequireApproval: []string{"write_file", "run_command", "mcp_*"},
		Deny:            []string{"run_forbidden"},
	}
	ctx := context.Background()

	ro := NewPolicy(cfg, config.ApprovalReadOnly)
	if err := ro.Authorize(ctx, req("read_file"), nil); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"write_file", "run_command", "mcp_x_y"} {
		if err := ro.Authorize(ctx, req(tool), &fakeApprover{decision: DecisionAllowOnce}); err == nil {
			t.Fatalf("read-only should deny %s", tool)
		}
	}

	auto := NewPolicy(cfg, "accept-edits")
	if err := auto.Authorize(ctx, req("write_file"), nil); err == nil {
		t.Fatal("auto-edit must respect explicit approval rules")
	}
	if err := auto.Authorize(ctx, req("edit_file"), nil); err != nil {
		t.Fatalf("auto-edit default edit: %v", err)
	}
	if err := auto.Authorize(ctx, req("run_command"), nil); err == nil {
		t.Fatal("auto-edit should ask for command")
	}

	full := NewPolicy(cfg, config.ApprovalFullAuto)
	for _, tool := range []string{"write_file", "run_command", "mcp_x_y"} {
		if err := full.Authorize(ctx, req(tool), nil); err != nil {
			t.Fatalf("full-auto %s: %v", tool, err)
		}
	}
	if err := full.Authorize(ctx, req("run_forbidden"), nil); err == nil {
		t.Fatal("explicit deny must win over full-auto")
	}

	full.SetMode(config.ApprovalAsk)
	if full.Mode() != config.ApprovalAsk {
		t.Fatalf("mode = %q", full.Mode())
	}
}

func TestScopedApprovals(t *testing.T) {
	p := NewPolicy(config.PermissionsConfig{
		CommandRules: []config.CommandRule{
			{Prefix: []string{"go", "test"}, Action: "allow"},
		},
		PathRules: []config.PathRule{
			{Tool: "write_file", Path: "private/**", Action: "deny"},
		},
	}, config.ApprovalAutoEdit)
	ctx := t.Context()
	cmd := func(command, cwd string) ApprovalRequest {
		return ApprovalRequest{ToolName: "run_command", Args: map[string]any{"command": command, "cwd": cwd}}
	}
	if err := p.Authorize(ctx, cmd("go test ./...", "."), nil); err != nil {
		t.Fatal(err)
	}
	if err := p.Authorize(ctx, cmd("go testing", "."), nil); err == nil {
		t.Fatal("command prefix matched a partial word")
	}
	r := cmd("gofmt main.go", ".")
	if err := p.Authorize(ctx, r, &fakeApprover{decision: DecisionAllowSession}); err != nil {
		t.Fatal(err)
	}
	if err := p.Authorize(ctx, r, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.Authorize(ctx, cmd("gofmt main.go", "other"), nil); err == nil {
		t.Fatal("session approval applied to a different directory")
	}
	p.RevokeSession("run_command")
	if err := p.Authorize(ctx, r, nil); err == nil {
		t.Fatal("revoked grant still active")
	}
	if err := p.Authorize(ctx, ApprovalRequest{ToolName: "write_file", Path: "private/nested/file"}, AutoApprover{}); err == nil {
		t.Fatal("deny rule did not cover nested path")
	}
	if err := p.Authorize(WithReadOnly(ctx), ApprovalRequest{ToolName: "write_file", Path: "src/file"}, AutoApprover{}); err == nil {
		t.Fatal("read-only turn approved writes")
	}
}
