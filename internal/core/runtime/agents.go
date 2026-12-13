package runtime

import (
	"context"
	"errors"
	"strings"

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
	return r.Engine.Cancel(childID), nil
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
	r.Engine.Steer(childID, instruction)
	return nil
}

// AgentRunning reports whether a child session currently has a running turn.
func (r *Runtime) AgentRunning(childID string) bool {
	return r.Engine.Running(childID)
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
