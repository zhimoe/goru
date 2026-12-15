package runtime

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/zhimoe/mote/internal/core/engine"
)

// Only immutable delegation constraints survive a turn. Never retain the
// parent's stream, interactive callbacks, prompt, or request context.
type agentScope struct {
	tree     *agentTree
	budget   *engine.TurnBudget
	allowed  []string
	mode     string
	depth    int
	readOnly bool
}

func intersectTools(a, b []string) []string {
	if a == nil {
		return slices.Clone(b)
	}
	if b == nil {
		return slices.Clone(a)
	}
	out := []string{}
	for _, name := range a {
		if slices.Contains(b, name) {
			out = append(out, name)
		}
	}
	return out
}

func narrowerMode(modes ...string) string {
	for _, mode := range []string{"plan", "ask", "auto", "yolo"} {
		if slices.Contains(modes, mode) {
			return mode
		}
	}
	return "ask"
}

// SendAgent starts another background turn on an idle child. Reconstructing
// its original tool ceiling from a transcript after restart would be unsafe.
func (r *Runtime) SendAgent(ctx context.Context, parentID, id, message string, allowed []string) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("message is required")
	}
	tc := turnContextFrom(ctx)
	if tc.noBackground {
		return errors.New("background follow-ups are unavailable in one-shot mode")
	}
	parent := engine.CurrentTurn(ctx)
	if parent == nil {
		release, err := r.reserveIdle(parentID)
		if err != nil {
			return err
		}
		defer release()
	} else if parentID != tc.sessionID {
		return errors.New("invalid parent session")
	}
	sess, err := r.agentSession(ctx, parentID, id)
	if err != nil {
		return err
	}
	r.mu.RLock()
	prof, ok := r.Subagents[sess.AgentProfile]
	r.mu.RUnlock()
	if !ok || prof.MaxTurns < 0 {
		return errors.New("agent profile unavailable")
	}
	r.agentMu.Lock()
	defer r.agentMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.baseCtx.Err(); err != nil {
		return err
	}
	if r.background[id] != nil || r.Engine.Running(id) {
		return engine.ErrSessionBusy
	}
	scope, ok := r.agentScopes[id]
	if !ok {
		return errors.New("original agent scope unavailable; spawn a new agent")
	}
	mode := r.Policy.SessionMode(parentID)
	if parent != nil {
		scope.budget = parent.Budget()
		mode = parent.Mode
		allowed = intersectTools(allowed, tc.allowed)
	}
	if scope.budget.Exhausted() {
		return errors.New("agent budget exhausted")
	}
	release, ok := scope.budget.TrySubagent()
	if !ok {
		return errors.New("parallel subagent limit reached")
	}
	scope.mode = narrowerMode(scope.mode, mode, sess.PermissionMode)
	scope.allowed = intersectTools(intersectTools(scope.allowed, allowed), prof.AllowedTools)
	scope.readOnly = scope.readOnly || prof.ReadOnly || tc.readOnly || scope.tree == nil
	in := engine.TurnInput{
		SessionID: id, Prompt: message, Model: sess.Model, SystemExtra: prof.SystemPrompt,
		MaxTurns: cmp.Or(prof.MaxTurns, 15), Depth: scope.depth,
		ReadOnly: scope.readOnly, AllowedTools: scope.allowed, ApprovalMode: scope.mode,
	}
	if scope.tree != nil {
		scope.tree.bind(&in)
	}
	r.startAgentLocked(scope.budget, in, release)
	return nil
}
