package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
)

func (s *Server) persistJob(ctx context.Context, j store.Job) error {
	if s.jobs != nil {
		return s.jobs.Enqueue(ctx, j)
	}
	if j.FromQueue || j.Run.Status == protocol.TurnRunQueued {
		q, ok := s.rt.Store.(interface{ SaveQueuedJob(store.Job) error })
		if !ok {
			return errors.New("queue unavailable")
		}
		if err := q.SaveQueuedJob(j); err != nil {
			return err
		}
	} else if err := s.rt.Store.SaveTurnRun(ctx, j.Run); err != nil {
		return err
	}
	if j.Key != "" {
		s.keyMu.Lock()
		defer s.keyMu.Unlock()
		sid := j.Run.SessionID
		if s.keys[sid] == nil {
			s.keys[sid] = map[string]requestKey{}
		}
		s.keys[sid][j.Key] = requestKey{j.Run.TurnID, j.Digest}
	}
	return nil
}

func (s *Server) publishQueueLocked(b *sessionBroker, sid string) {
	b.PublishLocked(protocol.Event{SessionID: sid, Type: protocol.EventQueueUpdate, Payload: s.rt.QueueUpdatePayload(s.lifetime, sid)})
}

// Keep the session reserved from the previous done event through promotion.
// Legacy follow-ups run only on success. Explicit enqueue survives cancellation.
func (s *Server) advanceLocked(b *sessionBroker, sid string, includeLegacy bool) {
	if b.ActiveTurnLocked() != "" || b.ClosedLocked() || s.lifetime.Err() != nil {
		b.Unlock()
		return
	}
	q, ok := s.rt.Store.(store.FollowUpQueue)
	if !ok {
		b.Unlock()
		return
	}
	items, err := q.ListFollowUps(s.lifetime, sid)
	if err != nil || len(items) == 0 {
		b.Unlock()
		return
	}
	item := items[0]
	if !includeLegacy {
		run, err := s.rt.Store.GetTurnRun(s.lifetime, sid, item.ID)
		if err != nil || run.Status != protocol.TurnRunQueued {
			b.Unlock()
			return
		}
	}
	job := store.Job{RequestID: item.RequestID, FromQueue: true, Run: protocol.TurnRun{SessionID: sid, TurnID: item.ID}, Prompt: item.Text, Images: item.Images, Schema: item.Schema}
	if _, status, err := s.startLocked(s.lifetime, b, job, false); err != nil && s.lifetime.Err() == nil {
		s.logger.Warn("promote queued turn", "session_id", sid, "turn_id", item.ID, "status", status)
	}
}

func (s *Server) handleRetry(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeJSON(w, 400, map[string]string{"error": "a new Idempotency-Key is required"})
		return
	}
	db, ok := s.jobs.(interface {
		InterruptedJob(context.Context, string, string) (store.Job, error)
	})
	if !ok {
		writeJSON(w, 409, map[string]string{"error": "retry requires durable job history"})
		return
	}
	sid, tid := r.PathValue("id"), r.PathValue("turnID")
	old, err := db.InterruptedJob(r.Context(), sid, tid)
	if errors.Is(err, store.ErrNotFound) {
		if _, err := s.rt.Store.GetTurnRun(r.Context(), sid, tid); errors.Is(err, store.ErrNotFound) {
			writeJSON(w, 404, map[string]string{"error": "run not found"})
			return
		}
		writeJSON(w, 409, map[string]string{"error": "only interrupted jobs with a saved request can be retried"})
		return
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "could not load interrupted job"})
		return
	}
	job := store.Job{Run: protocol.TurnRun{SessionID: sid}, Prompt: old.Prompt, Schema: old.Schema, Images: old.Images, Key: key, RetryOf: tid, RequestID: r.Header.Get("X-Request-ID")}
	trace, status, err := s.startTurn(r.Context(), job, false)
	if err != nil {
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, status, map[string]any{"session_id": sid, "trace": trace, "retry_of": tid})
}
