package store

import (
	"context"
	"database/sql"

	"github.com/zhimoe/mote/internal/protocol"
)

func (s *SQLiteStore) CreateBranch(ctx context.Context, child protocol.Session, msgs []protocol.Message, ids map[string]string) error {
	return s.snapshotTx(ctx, child.ParentSession, func(tx *sql.Tx) error {
		if err := s.insertSession(ctx, tx, child); err != nil {
			return err
		}
		for _, msg := range msgs {
			if msg.SessionID != child.ID {
				return ErrInvalidBranch
			}
			if err := appendMessageTx(ctx, tx, msg); err != nil {
				return err
			}
		}
		for oldID, newID := range ids {
			if _, err := tx.ExecContext(ctx, `INSERT INTO context_replacements(session_id,message_id,reason,replacement,original_bytes,spill_path,created_at)
 SELECT ?,?,reason,replacement,original_bytes,spill_path,created_at FROM context_replacements WHERE session_id=? AND message_id=?`, child.ID, newID, child.ParentSession, oldID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *MemoryStore) CreateBranch(ctx context.Context, child protocol.Session, msgs []protocol.Message, ids map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[child.ParentSession]; !ok {
		return ErrNotFound
	}
	if _, ok := m.sessions[child.ID]; ok {
		return ErrSessionExists
	}
	seen := make(map[string]bool, len(msgs))
	for _, msg := range msgs {
		if _, ok := m.messages[msg.ID]; ok || seen[msg.ID] || msg.SessionID != child.ID {
			return ErrInvalidBranch
		}
		seen[msg.ID] = true
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.sessions[child.ID] = cloneSession(child)
	for _, msg := range msgs {
		m.messages[msg.ID] = msg
		m.sessMsgs[child.ID] = append(m.sessMsgs[child.ID], msg.ID)
	}
	return m.copyReplacementsLocked(child.ParentSession, child.ID, ids)
}
