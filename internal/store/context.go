package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ContextReplacement records that a stored tool result was replaced by a
// compact placeholder for model context while the original message remains
// unchanged in the message tree.
type ContextReplacement struct {
	SessionID     string    `json:"session_id"`
	MessageID     string    `json:"message_id"`
	Reason        string    `json:"reason"`
	Replacement   string    `json:"replacement"`
	OriginalBytes int       `json:"original_bytes"`
	SpillPath     string    `json:"spill_path,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// ContextReplacementStore persists context pruning decisions so resume and
// fork see the same model context.
type ContextReplacementStore interface {
	SaveContextReplacement(context.Context, ContextReplacement) error
	ListContextReplacements(context.Context, string) ([]ContextReplacement, error)
	CopyContextReplacements(context.Context, string, string, map[string]string) error
}

func (s *SQLiteStore) SaveContextReplacement(ctx context.Context, r ContextReplacement) error {
	if err := s.checkOwner(ctx, r.SessionID); err != nil {
		return err
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO context_replacements(session_id,message_id,reason,replacement,original_bytes,spill_path,created_at)
 VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(session_id,message_id) DO UPDATE SET reason=excluded.reason,replacement=excluded.replacement,original_bytes=excluded.original_bytes,spill_path=excluded.spill_path,created_at=excluded.created_at`,
		r.SessionID, r.MessageID, r.Reason, r.Replacement, r.OriginalBytes, r.SpillPath, r.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *SQLiteStore) ListContextReplacements(ctx context.Context, sid string) (out []ContextReplacement, err error) {
	if err := s.checkOwner(ctx, sid); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT session_id,message_id,reason,replacement,original_bytes,spill_path,created_at FROM context_replacements WHERE session_id=? ORDER BY created_at", sid)
	if err != nil {
		return nil, err
	}
	defer func() {
		if e := rows.Close(); err == nil {
			err = e
		}
	}()
	for rows.Next() {
		var item ContextReplacement
		var created string
		if err := rows.Scan(&item.SessionID, &item.MessageID, &item.Reason, &item.Replacement, &item.OriginalBytes, &item.SpillPath, &created); err != nil {
			return nil, err
		}
		item.CreatedAt, err = parseQueueTime(created)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) CopyContextReplacements(ctx context.Context, fromSID, toSID string, idMap map[string]string) (err error) {
	items, err := s.ListContextReplacements(ctx, fromSID)
	if err != nil {
		return err
	}
	if len(items) == 0 || len(idMap) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if e := tx.Rollback(); e != nil && !errors.Is(e, sql.ErrTxDone) {
			err = errors.Join(err, e)
		}
	}()
	for _, item := range items {
		newID := idMap[item.MessageID]
		if newID == "" {
			continue
		}
		if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO context_replacements(session_id,message_id,reason,replacement,original_bytes,spill_path,created_at)
 VALUES(?,?,?,?,?,?,?)`, toSID, newID, item.Reason, item.Replacement, item.OriginalBytes, item.SpillPath, queueTime(item.CreatedAt)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (m *MemoryStore) SaveContextReplacement(_ context.Context, r ContextReplacement) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[r.SessionID]; !ok {
		return ErrNotFound
	}
	if m.replacements == nil {
		m.replacements = make(map[string]map[string]ContextReplacement)
	}
	if m.replacements[r.SessionID] == nil {
		m.replacements[r.SessionID] = make(map[string]ContextReplacement)
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	m.replacements[r.SessionID][r.MessageID] = r
	return nil
}

func (m *MemoryStore) ListContextReplacements(_ context.Context, sid string) ([]ContextReplacement, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []ContextReplacement
	for _, item := range m.replacements[sid] {
		out = append(out, item)
	}
	return out, nil
}

func (m *MemoryStore) CopyContextReplacements(_ context.Context, fromSID, toSID string, idMap map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.replacements[fromSID]
	if len(src) == 0 || len(idMap) == 0 {
		return nil
	}
	if _, ok := m.sessions[toSID]; !ok {
		return ErrNotFound
	}
	if m.replacements == nil {
		m.replacements = make(map[string]map[string]ContextReplacement)
	}
	if m.replacements[toSID] == nil {
		m.replacements[toSID] = make(map[string]ContextReplacement)
	}
	for oldID, item := range src {
		newID := idMap[oldID]
		if newID == "" {
			continue
		}
		item.SessionID = toSID
		item.MessageID = newID
		m.replacements[toSID][newID] = item
	}
	return nil
}
