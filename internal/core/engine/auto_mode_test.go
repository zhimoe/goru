package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/config"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/security"
	"github.com/zhimoe/mote/internal/tools"
)

func TestAutoModeGateAllowsOrdinaryShellAndGuardsSensitive(t *testing.T) {
	e, _ := newTestEngineWithSQLite(t, t.TempDir())
	registry := tools.NewRegistry()
	registry.MustRegister(&tools.FuncTool{
		ToolName: "run_command", Risk: protocol.RiskExec,
		ExecuteFn: func(context.Context, map[string]any) (string, error) { return "ran", nil },
	})
	e.registry = registry
	e.policy = security.NewPolicyEngine(e.cfg.Workspace, config.PermissionsConfig{Mode: "auto"})
	if _, err := e.EnsureSession(t.Context(), "auto", "auto", "", ""); err != nil {
		t.Fatal(err)
	}
	state := &TurnState{ID: "turn-1", Mode: "auto"}
	ctx := context.WithValue(t.Context(), stateKey{}, state)

	// Ordinary compound shell commands run without an approval hook in auto mode.
	res, _ := e.ExecuteToolGate(ctx, "auto", "turn-1", protocol.ToolCall{
		ID: "1", Name: "run_command",
		Arguments: map[string]any{"command": "cd /tmp && ls | sed -n '1,5p'"},
	}, false, nil, nil)
	if res.IsError {
		t.Fatalf("auto blocked ordinary command: %+v", res)
	}

	// Destructive commands ask; without an interactive handler they are denied.
	res, _ = e.ExecuteToolGate(ctx, "auto", "turn-1", protocol.ToolCall{
		ID: "2", Name: "run_command", Arguments: map[string]any{"command": "git reset --hard"},
	}, false, nil, nil)
	if !res.IsError || !strings.Contains(res.Content, "destructive command") {
		t.Fatalf("expected destructive command approval denial, got %+v", res)
	}
	var asked []string
	hook := protocol.ApprovalHookFunc(func(_ context.Context, req protocol.ApprovalRequest) (protocol.ApprovalDecision, error) {
		asked = append(asked, req.Reason)
		return protocol.ApprovalDecision{Approved: true}, nil
	})
	res, _ = e.ExecuteToolGate(ctx, "auto", "turn-1", protocol.ToolCall{
		ID: "3", Name: "run_command", Arguments: map[string]any{"command": "git reset --hard"},
	}, false, hook, nil)
	if res.IsError || len(asked) != 1 || !strings.Contains(asked[0], "destructive command") {
		t.Fatalf("expected destructive approval, res=%+v asked=%v", res, asked)
	}

	// Credential commands ask even in auto mode and are not bypassed by session grants.
	res, _ = e.ExecuteToolGate(ctx, "auto", "turn-1", protocol.ToolCall{
		ID: "4", Name: "run_command", Arguments: map[string]any{"command": "cat auth.json"},
	}, false, hook, nil)
	if res.IsError || len(asked) != 2 || !strings.Contains(asked[1], "sensitive command") {
		t.Fatalf("expected sensitive approval, res=%+v asked=%v", res, asked)
	}
}
