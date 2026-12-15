package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/security"
	"github.com/zhimoe/goru/internal/tools"
)

// ErrApprovalRequired is returned when a user-initiated command needs an
// explicit confirmation from the TUI.
var ErrApprovalRequired = errors.New("command requires approval")

// RunBackgroundCommand starts a user-initiated background shell job after
// evaluating the same policy used for agent tool calls. approved bypasses only
// the ask decision; deny rules, dangerous commands, and plan mode still win.
func (r *Runtime) RunBackgroundCommand(ctx context.Context, sessionID, command string, approved bool) (string, error) {
	return r.StartTerminal(ctx, sessionID, command, approved, false)
}

func (r *Runtime) StartTerminal(ctx context.Context, sessionID, command string, approved, tty bool) (string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", errors.New("command is required")
	}
	args := map[string]any{"command": command, "background": true}
	if tty {
		args["tty"] = true
		args["timeout_sec"] = 3600
	}
	decision, reason := r.Policy.Evaluate(sessionID, "run_command", protocol.RiskExec, args)
	switch decision {
	case security.DecisionDeny:
		r.recordUserCommandAudit(ctx, sessionID, "deny", reason)
		return "", fmt.Errorf("blocked: %s", reason)
	case security.DecisionAsk:
		if !approved {
			return "", ErrApprovalRequired
		}
		r.recordUserCommandAudit(ctx, sessionID, "prompt_allow", reason)
	}
	tool, ok := r.Registry.Get("run_command")
	if !ok {
		return "", errors.New("run_command tool is not available")
	}
	out, err := tool.Execute(tools.WithScope(ctx, sessionID, nil), args)
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	r.recordUserCommandAudit(ctx, sessionID, outcome, command)
	return out, err
}

func (r *Runtime) recordUserCommandAudit(ctx context.Context, sessionID, outcome, detail string) {
	if r.Auditor == nil {
		return
	}
	_ = r.Auditor.Record(ctx, protocol.AuditEvent{
		Timestamp: time.Now().UTC(),
		SessionID: sessionID,
		Category:  "tool",
		Action:    "run_command",
		Outcome:   outcome,
		RiskLevel: protocol.RiskExec,
		Actor:     "user",
		Target:    "background",
		Details:   map[string]any{"reason": detail},
	})
}
