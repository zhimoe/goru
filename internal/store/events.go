package store

import (
	"context"
	"encoding/json/v2"
	"github.com/zhimoe/goru/internal/protocol"
	"slices"
)

const eventRetention = 8192

func (m *MemoryStore) AppendEvent(_ context.Context, e protocol.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := append(m.events[e.SessionID], e)
	if len(list) > eventRetention {
		list[0] = protocol.Event{}
		list = list[1:]
	}
	m.events[e.SessionID] = list
	return nil
}
func (m *MemoryStore) EventsAfter(_ context.Context, id string, cursor int64) ([]protocol.Event, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.events[id]
	if len(list) == 0 {
		return nil, nil
	}
	if cursor == 0 {
		return slices.Clone(list[len(list)-1:]), nil
	}
	i, _ := slices.BinarySearchFunc(list, cursor, func(e protocol.Event, v int64) int { return int(e.Seq - v) })
	for i < len(list) && list[i].Seq <= cursor {
		i++
	}
	return slices.Clone(list[i:]), nil
}
func (s *SQLiteStore) AppendEvent(ctx context.Context, e protocol.Event) error {
	if err := s.checkOwner(ctx, e.SessionID); err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO session_events VALUES(?,?,?)", e.SessionID, e.Seq, data)
	if err == nil && e.Seq%128 == 0 {
		_, err = s.db.ExecContext(ctx, "DELETE FROM session_events WHERE session_id=? AND seq<=?", e.SessionID, e.Seq-eventRetention)
	}
	return err
}
func (s *SQLiteStore) EventsAfter(ctx context.Context, id string, cursor int64) (result []protocol.Event, err error) {
	if err := s.checkOwner(ctx, id); err != nil {
		return nil, err
	}
	query := "SELECT event FROM session_events WHERE session_id=? AND seq>? ORDER BY seq"
	if cursor == 0 {
		query += " DESC LIMIT 1"
	}
	rows, err := s.db.QueryContext(ctx, query, id, cursor)
	if err != nil {
		return nil, err
	}
	defer func() {
		if e := rows.Close(); err == nil {
			err = e
		}
	}()
	var events []protocol.Event
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var ev protocol.Event
		if err := json.Unmarshal(data, &ev); err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	return events, rows.Err()
}
