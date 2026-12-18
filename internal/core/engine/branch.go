package engine

import (
	"cmp"
	"context"
	"time"
	"uuid"

	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/store"
)

// Fork creates a new session branched from sessionID at atMsgID (or current head if empty).
func (e *Engine) Fork(ctx context.Context, sessionID, atMsgID, title string) (protocol.Session, error) {
	src, err := e.store.GetSession(ctx, sessionID)
	if err != nil {
		return protocol.Session{}, err
	}
	msgs, err := e.store.ListBranch(ctx, sessionID, atMsgID)
	if err != nil {
		return protocol.Session{}, err
	}
	now := time.Now().UTC()
	settings := src.Settings.Clone()
	settings.AgentScopeSet = false
	settings.AgentAllowedSet = false
	settings.AgentAllowedTools = nil
	settings.AgentMode = ""
	settings.AgentReadOnly = false
	settings.AgentDepth = 0
	settings.AgentIsolated = false
	forked := protocol.Session{
		ID:             uuid.New().String(),
		Title:          cmp.Or(title, src.Title+" (fork)"),
		Workspace:      src.Workspace,
		Provider:       src.Provider,
		Model:          src.Model,
		ParentSession:  src.ID,
		PermissionMode: src.PermissionMode,
		Settings:       settings,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := e.store.CreateSession(ctx, forked); err != nil {
		return protocol.Session{}, err
	}
	if forked.PermissionMode != "" {
		if err := e.policy.SetSessionMode(forked.ID, forked.PermissionMode); err != nil {
			return protocol.Session{}, err
		}
	}
	var parentID string
	idMap := make(map[string]string, len(msgs))
	for _, m := range msgs {
		nm := m
		nm.ID = uuid.New().String()
		nm.ParentID = parentID
		nm.SessionID = forked.ID
		if err := e.store.AppendMessage(ctx, nm); err != nil {
			return protocol.Session{}, err
		}
		idMap[m.ID] = nm.ID
		parentID = nm.ID
	}
	if rs, ok := e.store.(store.ContextReplacementStore); ok && len(idMap) > 0 {
		if err := rs.CopyContextReplacements(ctx, sessionID, forked.ID, idMap); err != nil {
			return protocol.Session{}, err
		}
	}
	forked.HeadEventID = parentID
	e.mu.RLock()
	choice, ok := e.sessions[sessionID]
	e.mu.RUnlock()
	if ok {
		e.SetSessionModel(forked.ID, choice)
	}
	return forked, nil
}
