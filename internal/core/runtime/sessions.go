package runtime

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
)

// RenameSession updates a session title in the current workspace.
func (r *Runtime) RenameSession(ctx context.Context, id, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("title required")
	}
	sess, err := r.Store.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if sess.Workspace != r.Config.Workspace {
		return store.ErrNotFound
	}
	sess.Title = title
	sess.UpdatedAt = time.Now().UTC()
	return r.Store.UpdateSession(ctx, sess)
}

// NewSession creates a fresh session using the currently active provider/model.
func (r *Runtime) NewSession(ctx context.Context, title string) (protocol.Session, error) {
	return r.Engine.EnsureSession(ctx, "", strings.TrimSpace(title), "", "")
}

// LoadSession loads a session and its active branch, and restores its model when possible.
func (r *Runtime) LoadSession(ctx context.Context, id string) (protocol.Session, []protocol.Message, error) {
	sess, err := r.Store.GetSession(ctx, id)
	if err != nil {
		return protocol.Session{}, nil, err
	}
	if sess.Workspace != r.Config.Workspace {
		return protocol.Session{}, nil, store.ErrNotFound
	}
	msgs, err := r.Store.ListBranch(ctx, id, "")
	if err != nil {
		return protocol.Session{}, nil, err
	}
	if sess.PermissionMode != "" {
		_ = r.Policy.SetSessionMode(sess.ID, sess.PermissionMode)
	}
	if strings.TrimSpace(sess.Provider) != "" {
		// A missing key should not make an otherwise readable transcript
		// impossible to open. The next turn will surface the credential error.
		_ = r.SwitchSessionModel(sess.ID, sess.Provider, sess.Model)
	}
	return sess, msgs, nil
}

// SetSessionMode updates the policy and persists the canonical mode on the session.
func (r *Runtime) SetSessionMode(ctx context.Context, id, mode string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.New("session id required")
	}
	normalized, err := config.ParsePermissionMode(mode)
	if err != nil {
		return "", err
	}
	if err := r.Policy.SetSessionMode(id, normalized); err != nil {
		return "", err
	}
	sess, err := r.Store.GetSession(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return normalized, nil
		}
		return "", err
	}
	if sess.Workspace != r.Config.Workspace {
		return "", store.ErrNotFound
	}
	sess.PermissionMode = normalized
	sess.UpdatedAt = time.Now().UTC()
	if err := r.Store.UpdateSession(ctx, sess); err != nil {
		return "", err
	}
	return normalized, nil
}

// SessionUsage sums persisted turn traces for a session.
func (r *Runtime) SessionUsage(ctx context.Context, id string) (protocol.Usage, int, error) {
	traces, err := r.Store.ListTraces(ctx, id, 1000)
	if err != nil {
		return protocol.Usage{}, 0, err
	}
	var usage protocol.Usage
	for _, tr := range traces {
		usage.Add(tr.Usage)
	}
	return usage, len(traces), nil
}
