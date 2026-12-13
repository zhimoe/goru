package runtime

import (
	"context"
	"errors"
	"strings"

	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
)

// ListAgents returns child sessions spawned from parentID. Forks (AgentProfile
// empty) are deliberately excluded.
func (r *Runtime) ListAgents(ctx context.Context, parentID string) ([]protocol.Session, error) {
	parentID = strings.TrimSpace(parentID)
	if parentID == "" {
		return nil, errors.New("parent session id required")
	}
	sessions, err := r.Store.ListSessions(ctx, 0)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.Session, 0)
	for _, sess := range sessions {
		if sess.Workspace != r.Config.Workspace {
			continue
		}
		if sess.ParentSession == parentID && strings.TrimSpace(sess.AgentProfile) != "" {
			out = append(out, sess)
		}
	}
	return out, nil
}

// AgentReport loads a child agent's transcript after validating ownership.
func (r *Runtime) AgentReport(ctx context.Context, parentID, childID string) (protocol.Session, []protocol.Message, error) {
	if err := r.validateAgent(ctx, parentID, childID); err != nil {
		return protocol.Session{}, nil, err
	}
	sess, err := r.Store.GetSession(ctx, childID)
	if err != nil {
		return protocol.Session{}, nil, err
	}
	msgs, err := r.Store.ListBranch(ctx, childID, "")
	if err != nil {
		return protocol.Session{}, nil, err
	}
	return sess, msgs, nil
}

// StopAgent cancels a running child agent after validating ownership.
func (r *Runtime) StopAgent(ctx context.Context, parentID, childID string) (bool, error) {
	if err := r.validateAgent(ctx, parentID, childID); err != nil {
		return false, err
	}
	return r.cancelAgent(childID), nil
}

// SteerAgent injects a steering instruction into a running child agent.
func (r *Runtime) SteerAgent(ctx context.Context, parentID, childID, instruction string) error {
	if err := r.validateAgent(ctx, parentID, childID); err != nil {
		return err
	}
	if strings.TrimSpace(instruction) == "" {
		return errors.New("instruction is required")
	}
	if !r.Engine.Running(childID) {
		return errors.New("agent is not running")
	}
	return r.Engine.QueueSteer(ctx, childID, instruction)
}

// AgentRunning reports whether a child session currently has a running turn.
func (r *Runtime) AgentRunning(childID string) bool {
	r.agentMu.Lock()
	defer r.agentMu.Unlock()
	return r.background[childID] != nil || r.Engine.Running(childID)
}

func (r *Runtime) validateAgent(ctx context.Context, parentID, childID string) error {
	parentID = strings.TrimSpace(parentID)
	childID = strings.TrimSpace(childID)
	if parentID == "" || childID == "" {
		return errors.New("parent and child session ids are required")
	}
	sess, err := r.Store.GetSession(ctx, childID)
	if err != nil {
		return err
	}
	if sess.Workspace != r.Config.Workspace || sess.ParentSession != parentID || strings.TrimSpace(sess.AgentProfile) == "" {
		return store.ErrNotFound
	}
	return nil
}

// Register cancellation before handing the ID to the caller. Close fences
// registration with the same lock and waits for traces before closing stores.
func (r *Runtime) startBackgroundAgent(base context.Context, child turnContext, in engine.TurnInput, release func()) error {
	r.agentMu.Lock()
	defer r.agentMu.Unlock()
	if err := r.baseCtx.Err(); err != nil {
		return err
	}
	if r.background == nil {
		r.background = make(map[string]context.CancelFunc)
	}
	ctx, cancel := context.WithCancel(base)
	r.background[in.SessionID] = cancel
	// Parent transports can disappear as soon as the spawning turn returns.
	child.approvalHook, child.askHook = nil, nil
	in.ApprovalHook, in.AskHook = nil, nil
	r.agentWG.Go(func() {
		defer func() {
			cancel()
			release()
			r.agentMu.Lock()
			delete(r.background, in.SessionID)
			r.agentMu.Unlock()
		}()
		_, _ = r.Engine.RunTurn(withTurnContext(ctx, child), in, nil)
	})
	return nil
}

func (r *Runtime) cancelAgent(id string) bool {
	r.agentMu.Lock()
	cancel := r.background[id]
	r.agentMu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return r.Engine.Cancel(id)
}
