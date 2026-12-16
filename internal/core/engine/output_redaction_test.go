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

func TestToolOutputDeltaRedaction(t *testing.T) {
	e, _ := newTestEngineWithSQLite(t, t.TempDir())
	const secret = "test-only-secret-value"
	e.cfg.DataDir = t.TempDir()
	e.redactor = security.NewRedactor(secret)
	e.registry = tools.NewRegistry()
	e.registry.MustRegister(&tools.FuncTool{
		ToolName: "run_command", Risk: protocol.RiskExec,
		ExecuteFn: func(ctx context.Context, _ map[string]any) (string, error) {
			if sink := tools.OutputSink(ctx); sink != nil {
				sink("stdout", "before "+secret+" after")
			}
			return "done", nil
		},
	})
	e.policy = security.NewPolicyEngine(e.cfg.Workspace, config.PermissionsConfig{Mode: "yolo"})
	if _, err := e.EnsureSession(t.Context(), "output", "output", "", ""); err != nil {
		t.Fatal(err)
	}
	state := &TurnState{ID: "turn-1", Mode: "yolo"}
	var deltas strings.Builder
	send := func(typ protocol.EventType, payload map[string]any) {
		if typ == protocol.EventToolOutputDelta {
			if text, ok := payload["text"].(string); ok {
				deltas.WriteString(text)
			}
		}
	}
	state.Send = send
	ctx := context.WithValue(t.Context(), stateKey{}, state)
	res, trace := e.ExecuteToolGate(ctx, "output", "turn-1", protocol.ToolCall{
		ID: "call-1", Name: "run_command", Arguments: map[string]any{"command": "echo safe"},
	}, false, nil, send)
	if res.IsError || trace.Status != "ok" {
		t.Fatalf("gate result = %+v trace=%+v", res, trace)
	}
	got := deltas.String()
	if strings.Contains(got, secret) || !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("streamed output delta = %q", got)
	}
}
