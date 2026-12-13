package store

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/zhimoe/goru/internal/protocol"
)

// MemoryStore is an in-memory Store implementation for tests, --no-session, and embedded short tasks.
type MemoryStore struct {
	mu        sync.RWMutex
	sessions  map[string]protocol.Session
	messages  map[string]protocol.Message
	sessMsgs  map[string][]string
	blobs     map[string][]byte
	snapshots map[string][]protocol.FileSnapshot
	traces    map[string][]protocol.TurnTrace
	events    map[string][]protocol.Event
	runs      map[string][]protocol.TurnRun
	artifacts map[string][]artifactData
	audits    []protocol.AuditEvent
}

func NewMemory() *MemoryStore {
	return &MemoryStore{
		artifacts: make(map[string][]artifactData),
		sessions:  make(map[string]protocol.Session),
		messages:  make(map[string]protocol.Message),
		sessMsgs:  make(map[string][]string),
		blobs:     make(map[string][]byte),
		snapshots: make(map[string][]protocol.FileSnapshot),
		traces:    make(map[string][]protocol.TurnTrace),
		events:    make(map[string][]protocol.Event), runs: make(map[string][]protocol.TurnRun),
	}
}

func (m *MemoryStore) Close() error { return nil }

func (m *MemoryStore) CreateSession(_ context.Context, s protocol.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[s.ID] = s
	return nil
}

func (m *MemoryStore) GetSession(_ context.Context, id string) (protocol.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[id]
	if !ok {
		return protocol.Session{}, ErrNotFound
	}
	return s, nil
}

func (m *MemoryStore) ListSessions(_ context.Context, limit int) ([]protocol.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]protocol.Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b protocol.Session) int {
		return b.UpdatedAt.Compare(a.UpdatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) UpdateSession(_ context.Context, s protocol.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[s.ID]; !ok {
		return ErrNotFound
	}
	m.sessions[s.ID] = s
	return nil
}

func (m *MemoryStore) UpdateSessionMode(_ context.Context, workspace, id, mode string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok || s.Workspace != workspace {
		return ErrNotFound
	}
	s.PermissionMode = mode
	s.UpdatedAt = time.Now().UTC()
	m.sessions[id] = s
	return nil
}

func (m *MemoryStore) DeleteSession(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, id)
	for _, mid := range m.sessMsgs[id] {
		delete(m.messages, mid)
	}
	delete(m.sessMsgs, id)
	delete(m.snapshots, id)
	delete(m.traces, id)
	delete(m.runs, id)
	delete(m.events, id)
	delete(m.artifacts, id)
	return nil
}

func (m *MemoryStore) AppendMessage(_ context.Context, msg protocol.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages[msg.ID] = msg
	m.sessMsgs[msg.SessionID] = append(m.sessMsgs[msg.SessionID], msg.ID)
	if s, ok := m.sessions[msg.SessionID]; ok {
		s.HeadEventID = msg.ID
		s.UpdatedAt = msg.CreatedAt
		m.sessions[msg.SessionID] = s
	}
	return nil
}

func (m *MemoryStore) GetMessage(_ context.Context, id string) (protocol.Message, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	msg, ok := m.messages[id]
	if !ok {
		return protocol.Message{}, ErrNotFound
	}
	return msg, nil
}

func (m *MemoryStore) ListMessages(_ context.Context, sessionID string) ([]protocol.Message, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := m.sessMsgs[sessionID]
	out := make([]protocol.Message, 0, len(ids))
	for _, id := range ids {
		if msg, ok := m.messages[id]; ok {
			out = append(out, msg)
		}
	}
	return out, nil
}

func (m *MemoryStore) ListBranch(_ context.Context, sessionID string, headID string) ([]protocol.Message, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return nil, ErrNotFound
	}
	cur := cmp.Or(headID, s.HeadEventID)
	if cur == "" {
		return nil, nil
	}
	return branch(sessionID, cur, m.messages)
}

func (m *MemoryStore) PutBlob(_ context.Context, data []byte) (string, error) {
	h := HashBytes(data)
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.blobs[h]; !exists {
		m.blobs[h] = slices.Clone(data)
	}
	return h, nil
}

func (m *MemoryStore) GetBlob(_ context.Context, hash string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.blobs[hash]
	if !ok {
		return nil, ErrNotFound
	}
	return slices.Clone(b), nil
}

func (m *MemoryStore) SaveFileSnapshot(ctx context.Context, snaps ...protocol.FileSnapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, snap := range snaps {
		m.snapshots[snap.SessionID] = append(m.snapshots[snap.SessionID], snap)
	}
	return nil
}

func (m *MemoryStore) FinishSnapshots(_ context.Context, sid string, ids []string, applied bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	entries := m.snapshots[sid]
	for i := range entries {
		if slices.Contains(ids, entries[i].ID) {
			entries[i].Pending = false
		}
	}
	if !applied {
		m.snapshots[sid] = slices.DeleteFunc(entries, func(s protocol.FileSnapshot) bool { return slices.Contains(ids, s.ID) })
	}
	return nil
}

func (m *MemoryStore) ListFileSnapshots(_ context.Context, sessionID string) ([]protocol.FileSnapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.snapshots[sessionID]), nil
}

func (m *MemoryStore) SaveTrace(_ context.Context, trace protocol.TurnTrace) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.traces[trace.SessionID] = append(m.traces[trace.SessionID], trace)
	return nil
}

func (m *MemoryStore) SaveTurnRun(_ context.Context, run protocol.TurnRun) error {
	if err := run.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	runs := m.runs[run.SessionID]
	if i := slices.IndexFunc(runs, func(r protocol.TurnRun) bool { return r.TurnID == run.TurnID }); i >= 0 {
		runs[i] = run
		return nil
	}
	m.runs[run.SessionID] = append(runs, run)
	return nil
}

func (m *MemoryStore) GetTurnRun(_ context.Context, sessionID, turnID string) (protocol.TurnRun, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, run := range slices.Backward(m.runs[sessionID]) {
		if turnID == "" || run.TurnID == turnID {
			return run, nil
		}
	}
	return protocol.TurnRun{}, ErrNotFound
}

func (m *MemoryStore) ListTraces(_ context.Context, sessionID string, limit int) ([]protocol.TurnTrace, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := slices.Clone(m.traces[sessionID])
	slices.Reverse(list)
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

func (m *MemoryStore) AppendAudit(_ context.Context, evt protocol.AuditEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audits = append(m.audits, evt)
	return nil
}

func (m *MemoryStore) ListAudit(_ context.Context, sessionID string, limit int) ([]protocol.AuditEvent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []protocol.AuditEvent
	for i := len(m.audits) - 1; i >= 0; i-- {
		a := m.audits[i]
		if sessionID != "" && a.SessionID != sessionID {
			continue
		}
		out = append(out, a)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}
