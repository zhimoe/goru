package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"uuid"
)

type rateBudget struct {
	mu              sync.Mutex
	start           time.Time
	requests, heavy int
}

func (b *rateBudget) allow(heavy bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if time.Since(b.start) >= time.Second {
		b.start = time.Now()
		b.requests = 0
		b.heavy = 0
	}
	b.requests++
	if heavy {
		b.heavy++
	}
	return b.requests <= 128 && (!heavy || b.heavy <= 12)
}
func (s *Server) admit(w http.ResponseWriter, r *http.Request) bool {
	heavy := strings.HasSuffix(r.Pattern, "/compact") || strings.HasSuffix(r.Pattern, "/reload") || strings.HasSuffix(r.Pattern, "/prompt")
	if !s.rate.allow(heavy) {
		w.Header().Set("Retry-After", "1")
		writeJSON(w, 429, map[string]string{"error": "rate limit exceeded"})
		return false
	}
	if r.Method == "POST" && !strings.HasSuffix(r.Pattern, "/uploads") {
		limit := int64(1 << 20)
		if strings.HasSuffix(r.Pattern, "/prompt") {
			limit = 2 << 20
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		if err != nil {
			code := 400
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				code = 413
			}
			writeJSON(w, code, map[string]string{"error": err.Error()})
			return false
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
	}
	return true
}

func deliver[T any](mu *sync.Mutex, pending map[string]pendingReply[T], id, sid string, value T) bool {
	mu.Lock()
	p, ok := pending[id]
	if !ok || sid != "" && sid != p.sessionID {
		mu.Unlock()
		return false
	}
	delete(pending, id)
	mu.Unlock()
	// Hooks use unbuffered channels. A successful send means the waiter
	// actually received the decision before cancellation.
	if p.done == nil {
		return false
	}
	select {
	case p.ch <- value:
		return true
	case <-p.done:
		return false
	}
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.brokersMu.Lock()
	defer s.brokersMu.Unlock()
	b := s.brokers[id]
	if b != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.activeTurn != "" {
			writeJSON(w, 409, map[string]string{"error": "session busy"})
			return
		}
	}
	if _, err := s.rt.Store.GetSession(r.Context(), id); err != nil {
		writeJSON(w, 404, map[string]string{"error": "session not found"})
		return
	}
	if err := s.rt.DeleteSession(r.Context(), id); errors.Is(err, engine.ErrSessionBusy) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "session busy"})
		return
	} else if err != nil {
		writeJSON(w, 500, map[string]string{"error": "delete failed"})
		return
	}
	if b != nil {
		b.closed = true
		for ch := range b.subs {
			close(ch)
		}
		delete(s.brokers, id)
	}
	s.keyMu.Lock()
	delete(s.keys, id)
	s.keyMu.Unlock()
	w.WriteHeader(204)
}

type requestKey struct{ turn, digest string }

func digest(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }

func (s *Server) recoverQueue(q store.JobStore) {
	jobs, err := q.RecoverJobs(s.lifetime)
	if err != nil {
		if s.lifetime.Err() == nil {
			slog.Error("recover turn jobs", "error", err)
		}
		return
	}
	for _, job := range jobs {
		if _, _, err := s.startTurn(s.lifetime, job, false); err != nil && s.lifetime.Err() == nil {
			slog.Warn("resume queued turn", "error", err)
		}
	}
}

// The worker claims a durable job before running any user code.
func (s *Server) worker(ctx context.Context, j store.Job, cancel context.CancelFunc, run func(string) (protocol.TurnTrace, error)) (protocol.TurnTrace, error) {
	owner := uuid.New().String()
	if s.jobs != nil {
		if err := s.jobs.Lease(s.lifetime, j, owner); err != nil {
			return protocol.TurnTrace{}, err
		}
		done := make(chan struct{})
		defer close(done)
		go func() {
			tick := time.NewTicker(15 * time.Second)
			defer tick.Stop()
			for {
				select {
				case <-done:
					return
				case <-ctx.Done():
					return
				case <-tick.C:
					if err := s.jobs.Lease(ctx, j, owner); err != nil {
						cancel()
						return
					}
				}
			}
		}()
	}
	return run(owner)
}
