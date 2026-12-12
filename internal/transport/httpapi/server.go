package httpapi

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/coder/websocket"
	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
)

//go:embed webui.html
var webUIHTML []byte

const (
	ringBufferSize   = 512
	subQueueSize     = 128
	maxSocketTickets = 512
	socketTicketTTL  = 30 * time.Second
)

type sessionBroker struct {
	store   store.Store
	sid     string
	closed  bool
	touched time.Time

	mu         sync.Mutex
	activeTurn string
	cancel     context.CancelFunc
	maxRing    int
	subBufSize int
	evictedSeq int64
	lastSeq    int64
	draft      strings.Builder
	ring       []protocol.Event
	subs       map[chan protocol.Event]struct{}
	pending    map[string]protocol.Event
}

func newSessionBroker() *sessionBroker {
	// Seed new streams above old cursors. brokerFor restores the persisted watermark.
	startSeq := time.Now().UnixMicro()
	return &sessionBroker{
		maxRing:    ringBufferSize,
		subBufSize: subQueueSize,
		evictedSeq: startSeq,
		lastSeq:    startSeq,
		subs:       make(map[chan protocol.Event]struct{}),
		pending:    make(map[string]protocol.Event),
	}
}

func (b *sessionBroker) publish(ev protocol.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.publishLocked(ev)
}

func (b *sessionBroker) publishLocked(ev protocol.Event) protocol.Event {
	switch ev.Type {
	case protocol.EventTurnStart, protocol.EventToolCallStart, protocol.EventToolCallResult, protocol.EventDone:
		b.draft.Reset()
	case protocol.EventTextDelta:
		if text, ok := ev.Payload["text"].(string); ok {
			b.draft.WriteString(text)
		}
	}
	b.lastSeq++
	ev.Seq = b.lastSeq
	if ev.ID == "" {
		ev.ID = uuid.New().String()
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if b.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := b.store.AppendEvent(ctx, ev); err != nil {
			slog.Error("append event", "session_id", b.sid, "error", err)
		}
		cancel()
	}
	limit := b.maxRing
	if limit <= 0 {
		limit = ringBufferSize
	}
	b.ring = append(b.ring, ev)
	if len(b.ring) > limit {
		evictCount := len(b.ring) - limit
		b.evictedSeq = b.ring[evictCount-1].Seq
		b.ring = b.ring[evictCount:]
	}
	for ch := range b.subs {
		select {
		case ch <- ev:
		default:
			// Slow subscriber: disconnect explicitly so the client can reconnect with Last-Event-ID.
			delete(b.subs, ch)
			close(ch)
		}
	}
	return ev
}

func (b *sessionBroker) publishPending(id string, ev protocol.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pending[id] = b.publishLocked(ev)
}

func (b *sessionBroker) resolvePending(id string, ev protocol.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.pending, id)
	b.publishLocked(ev)
}

type sessionState struct {
	Busy             bool              `json:"busy"`
	ActiveTurnID     string            `json:"active_turn_id,omitempty"`
	LastSeq          int64             `json:"last_seq"`
	PendingApprovals []protocol.Event  `json:"pending_approvals"`
	PendingAsks      []protocol.Event  `json:"pending_asks"`
	LastTurn         *turnSummary      `json:"last_turn,omitempty"`
	LatestRun        *protocol.TurnRun `json:"latest_run,omitempty"`
}

type turnSummary struct {
	TurnID     string              `json:"turn_id"`
	StopReason protocol.StopReason `json:"stop_reason"`
	FinishedAt time.Time           `json:"finished_at"`
	DurationMS int64               `json:"duration_ms"`
}

func (b *sessionBroker) state() sessionState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stateLocked()
}

func (b *sessionBroker) stateLocked() sessionState {
	state := sessionState{
		Busy: b.activeTurn != "", ActiveTurnID: b.activeTurn, LastSeq: b.lastSeq,
		PendingApprovals: []protocol.Event{}, PendingAsks: []protocol.Event{},
	}
	for _, ev := range b.pending {
		switch ev.Type {
		case protocol.EventApprovalRequired:
			state.PendingApprovals = append(state.PendingApprovals, ev)
		case protocol.EventAskRequired:
			state.PendingAsks = append(state.PendingAsks, ev)
		}
	}
	bySequence := func(a, b protocol.Event) int { return cmp.Compare(a.Seq, b.Seq) }
	slices.SortFunc(state.PendingApprovals, bySequence)
	slices.SortFunc(state.PendingAsks, bySequence)
	return state
}

func (b *sessionBroker) subscribe(lastSeq int64) (ch chan protocol.Event, replay []protocol.Event, resync bool, state sessionState, unsub func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	qSize := b.subBufSize
	if qSize <= 0 {
		qSize = subQueueSize
	}
	ch = make(chan protocol.Event, qSize)
	if lastSeq > 0 {
		if b.store != nil && lastSeq < b.evictedSeq {
			events, err := b.store.EventsAfter(context.Background(), b.sid, lastSeq)
			if err != nil || int64(len(events)) != b.lastSeq-lastSeq {
				resync = true
			} else {
				replay = events
			}
		} else if lastSeq < b.evictedSeq || lastSeq > b.lastSeq {
			resync = true
		} else {
			for _, ev := range b.ring {
				if ev.Seq > lastSeq {
					replay = append(replay, ev)
				}
			}
		}
	}
	if b.closed {
		close(ch)
	} else {
		b.subs[ch] = struct{}{}
	}
	return ch, replay, resync, b.stateLocked(), func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

type pendingReply[T any] struct {
	sessionID string
	ch        chan T
	done      <-chan struct{}
}

type socketTicket struct {
	sessionID string
	expiresAt time.Time
}

// Server exposes the Goru Agent Kernel over HTTP + SSE + WebSocket and serves the embedded Web Terminal UI.
type Server struct {
	rate        rateBudget
	jobs        store.JobStore
	workers     chan struct{}
	rt          *runtime.Runtime
	bearerToken string
	enableWebUI bool
	lifetime    context.Context
	stop        context.CancelFunc
	turnsMu     sync.Mutex
	turns       sync.WaitGroup
	stopped     chan struct{}

	keyMu     sync.Mutex
	keys      map[string]map[string]requestKey
	brokersMu sync.Mutex
	brokers   map[string]*sessionBroker

	approvalsMu sync.Mutex
	approvals   map[string]pendingReply[protocol.ApprovalDecision]

	asksMu sync.Mutex
	asks   map[string]pendingReply[protocol.AskResponse]

	ticketsMu sync.Mutex
	tickets   map[string]socketTicket
}

func NewServer(rt *runtime.Runtime, bearerToken string, enableWebUI bool) *Server {
	if rt.Redactor != nil {
		rt.Redactor.AddSecrets(bearerToken)
	}
	lifetime, stop := context.WithCancel(context.Background())
	s := &Server{workers: make(chan struct{}, 8),
		rt:          rt,
		bearerToken: strings.TrimSpace(bearerToken),
		enableWebUI: enableWebUI,
		lifetime:    lifetime,
		stop:        stop,
		stopped:     make(chan struct{}),
		brokers:     make(map[string]*sessionBroker), keys: make(map[string]map[string]requestKey),
		approvals: make(map[string]pendingReply[protocol.ApprovalDecision]),
		asks:      make(map[string]pendingReply[protocol.AskResponse]),
		tickets:   make(map[string]socketTicket),
	}
	if q, ok := rt.Store.(store.JobStore); ok && rt.Engine != nil {
		s.jobs = q
		s.recoverQueue(q)
		s.turns.Go(func() {
			tick := time.NewTicker(30 * time.Second)
			defer tick.Stop()
			for {
				select {
				case <-s.lifetime.Done():
					return
				case <-tick.C:
					s.recoverQueue(q)
				}
			}
		})
	}
	return s
}

// Shutdown closes streams and waits for active turns to record their terminal status.
func (s *Server) Shutdown(ctx context.Context) error {
	s.turnsMu.Lock()
	if s.lifetime.Err() == nil {
		s.stop()
		go func() {
			s.turns.Wait()
			s.brokersMu.Lock()
			clear(s.brokers)
			s.keyMu.Lock()
			clear(s.keys)
			s.keyMu.Unlock()
			s.brokersMu.Unlock()
			close(s.stopped)
		}()
	}
	s.turnsMu.Unlock()
	select {
	case <-s.stopped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) brokerFor(sessionID string) *sessionBroker {
	s.brokersMu.Lock()
	defer s.brokersMu.Unlock()
	b, ok := s.brokers[sessionID]
	if !ok {
		for id, old := range s.brokers {
			if time.Since(old.touched) < 15*time.Minute {
				continue
			}
			old.mu.Lock()
			if old.activeTurn == "" && len(old.subs) == 0 && len(old.pending) == 0 {
				old.closed = true
				delete(s.brokers, id)
			}
			old.mu.Unlock()
		}
		b = newSessionBroker()
		b.store = s.rt.Store
		b.sid = sessionID

		if events, err := b.store.EventsAfter(s.lifetime, sessionID, 0); err == nil && len(events) > 0 {
			b.lastSeq = events[0].Seq
			b.evictedSeq = b.lastSeq
		}
		s.brokers[sessionID] = b
	}
	b.touched = time.Now()
	return b
}

// Handler builds the HTTP router using Go 1.27 method-aware ServeMux patterns.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": "2.0.0"})
	})

	if s.enableWebUI {
		mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(webUIHTML)
		})
	}

	mux.HandleFunc("GET /api/v1/doctor", s.auth(s.handleDoctor))
	mux.HandleFunc("GET /api/v1/audit", s.auth(s.handleAudit))
	mux.HandleFunc("POST /api/v1/model", s.auth(s.handleSwitchModel))
	mux.HandleFunc("POST /api/v1/mode", s.auth(s.handleSetMode))
	mux.HandleFunc("POST /api/v1/reload", s.auth(s.handleReload))

	mux.HandleFunc("DELETE /api/v1/sessions/{id}", s.auth(s.handleDelete))
	mux.HandleFunc("GET /api/v1/sessions", s.auth(s.handleListSessions))
	mux.HandleFunc("POST /api/v1/sessions", s.auth(s.handleCreateSession))
	mux.HandleFunc("GET /api/v1/sessions/{id}/messages", s.auth(s.handleListMessages))
	mux.HandleFunc("GET /api/v1/sessions/{id}/traces", s.auth(s.handleListTraces))
	mux.HandleFunc("GET /api/v1/sessions/{id}/state", s.auth(s.handleSessionState))
	mux.HandleFunc("GET /api/v1/sessions/{id}/runs/{turnID}", s.auth(s.handleTurnRun))
	mux.HandleFunc("POST /api/v1/sessions/{id}/prompt", s.auth(s.handlePrompt))
	mux.HandleFunc("POST /api/v1/sessions/{id}/steer", s.auth(s.handleSteer))
	mux.HandleFunc("POST /api/v1/sessions/{id}/cancel", s.auth(s.handleCancel))
	mux.HandleFunc("POST /api/v1/sessions/{id}/compact", s.auth(s.handleCompact))
	mux.HandleFunc("POST /api/v1/sessions/{id}/fork", s.auth(s.handleFork))
	mux.HandleFunc("POST /api/v1/sessions/{id}/rewind", s.auth(s.handleRewind))
	mux.HandleFunc("GET /api/v1/sessions/{id}/events", s.auth(s.handleSSE))
	mux.HandleFunc("POST /api/v1/sessions/{id}/ws-ticket", s.auth(s.handleSocketTicket))
	mux.HandleFunc("GET /api/v1/sessions/{id}/ws", s.auth(s.handleWS))

	mux.HandleFunc("POST /api/v1/approvals/{id}", s.auth(s.handleApproval))
	mux.HandleFunc("POST /api/v1/asks/{id}", s.auth(s.handleAsk))

	s.fileRoutes(mux)
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.bearerToken != "" {
			got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok {
				got = ""
			}
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.bearerToken)) != 1 {
				if r.Pattern != "GET /api/v1/sessions/{id}/ws" || !s.consumeSocketTicket(r.URL.Query().Get("ticket"), r.PathValue("id")) {
					writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
					return
				}
			}
		}
		if s.admit(w, r) {
			next(w, r)
		}
	}
}

func (s *Server) handleSocketTicket(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	if _, err := s.rt.Store.GetSession(r.Context(), sid); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	now := time.Now()
	token := rand.Text()
	s.ticketsMu.Lock()
	maps.DeleteFunc(s.tickets, func(_ string, ticket socketTicket) bool { return !now.Before(ticket.expiresAt) })
	if len(s.tickets) >= maxSocketTickets {
		s.ticketsMu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many pending WebSocket tickets"})
		return
	}
	s.tickets[token] = socketTicket{sessionID: sid, expiresAt: now.Add(socketTicketTTL)}
	s.ticketsMu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ticket": token})
}

func (s *Server) consumeSocketTicket(token, sessionID string) bool {
	s.ticketsMu.Lock()
	defer s.ticketsMu.Unlock()
	ticket, ok := s.tickets[token]
	if !ok || ticket.sessionID != sessionID || !time.Now().Before(ticket.expiresAt) {
		return false
	}
	delete(s.tickets, token)
	return true
}

func (s *Server) handleDoctor(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.rt.Doctor())
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("session_id")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	events, err := s.rt.Store.ListAudit(r.Context(), sid, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit_events": events})
}

func (s *Server) handleSwitchModel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Session  string `json:"session_id"`
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if _, err := s.rt.Store.GetSession(r.Context(), body.Session); err != nil {
		writeJSON(w, 400, map[string]string{"error": "valid session_id required"})
		return
	}
	if err := s.rt.SwitchSessionModel(body.Session, body.Provider, body.Model); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	p, m := s.rt.Engine.SessionModel(body.Session)
	writeJSON(w, http.StatusOK, map[string]any{"provider": p, "model": m})
}

func (s *Server) handleSetMode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Session string `json:"session_id"`
		Mode    string `json:"mode"`
	}
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if _, err := s.rt.Store.GetSession(r.Context(), body.Session); err != nil {
		writeJSON(w, 400, map[string]string{"error": "valid session_id required"})
		return
	}
	if err := s.rt.Policy.SetSessionMode(body.Session, body.Mode); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "mode": s.rt.Policy.SessionMode(body.Session)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": s.rt.Policy.SessionMode(body.Session)})
}

func (s *Server) handleReload(w http.ResponseWriter, r *http.Request) {
	if err := s.rt.Reload(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.rt.Doctor())
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.rt.Store.ListSessions(r.Context(), 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if r.ContentLength != 0 {
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
			return
		}
	}
	sid := cmp.Or(body.ID, uuid.New().String())
	sess, err := s.rt.Engine.EnsureSession(r.Context(), sid, body.Title, "", "")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	b := s.brokerFor(sid)
	b.mu.Lock()
	msgs, err := s.rt.Store.ListBranch(r.Context(), sid, "")
	cursor := b.lastSeq
	draft := b.draft.String()
	if len(msgs) > 0 && msgs[len(msgs)-1].Role == protocol.RoleAssistant {
		draft = ""
	}
	b.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs, "last_seq": cursor, "draft": draft})
}

func (s *Server) handleListTraces(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	traces, err := s.rt.Store.ListTraces(r.Context(), sid, 50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traces": traces})
}

func (s *Server) handleSessionState(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	if _, err := s.rt.Store.GetSession(r.Context(), sid); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	state := s.brokerFor(sid).state()
	traces, err := s.rt.Store.ListTraces(r.Context(), sid, 1)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not load the latest turn"})
		return
	}
	if len(traces) > 0 {
		trace := traces[0]
		state.LastTurn = &turnSummary{TurnID: trace.TurnID, StopReason: trace.StopReason, FinishedAt: trace.FinishedAt, DurationMS: trace.DurationMS}
	}
	run, err := s.getTurnRun(r.Context(), sid, "")
	if err == nil {
		state.LatestRun = &run
	} else if !errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not load the latest run"})
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleTurnRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.getTurnRun(r.Context(), r.PathValue("id"), r.PathValue("turnID"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "run not found"})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not load the run"})
	default:
		writeJSON(w, http.StatusOK, run)
	}
}

func (s *Server) getTurnRun(ctx context.Context, sid, turnID string) (protocol.TurnRun, error) {
	broker := s.brokerFor(sid)
	broker.mu.Lock()
	defer broker.mu.Unlock()
	run, err := s.rt.Store.GetTurnRun(ctx, sid, turnID)
	if err == nil && run.Status == protocol.TurnRunRunning && broker.activeTurn != run.TurnID {
		run.Status = protocol.TurnRunInterrupted
	}
	return run, err
}

func (s *Server) startTurn(ctx context.Context, job store.Job, wait bool) (protocol.TurnTrace, int, error) {
	sid, prompt := job.Run.SessionID, job.Prompt
	recovering := job.Run.TurnID != ""
	if sid == "" || strings.TrimSpace(sid) != sid {
		return protocol.TurnTrace{}, http.StatusBadRequest, fmt.Errorf("invalid session ID")
	}
	if strings.TrimSpace(prompt) == "" {
		return protocol.TurnTrace{}, http.StatusBadRequest, fmt.Errorf("prompt is required")
	}
	broker := s.brokerFor(sid)
	broker.mu.Lock()
	if broker.closed {
		broker.mu.Unlock()
		return protocol.TurnTrace{}, 409, fmt.Errorf("session closed")
	}
	if job.Key != "" && !recovering {
		job.Digest = digest(protocol.MarshalJSONString([]string{prompt, job.Schema}))
		job.Key = digest(job.Key)
		s.keyMu.Lock()
		prev := s.keys[sid][job.Key]
		s.keyMu.Unlock()
		if s.jobs != nil {
			turn, hash, err := s.jobs.LookupKey(ctx, sid, job.Key)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				broker.mu.Unlock()
				return protocol.TurnTrace{}, 500, err
			}
			prev = requestKey{turn, hash}
		}
		if prev.turn != "" {
			broker.mu.Unlock()
			if prev.digest != job.Digest {
				return protocol.TurnTrace{}, 409, fmt.Errorf("key reused with different request")
			}
			if wait {
				traces, err := s.rt.Store.ListTraces(ctx, sid, 0)
				if err != nil {
					return protocol.TurnTrace{}, 500, err
				}
				for _, tr := range traces {
					if tr.TurnID == prev.turn {
						return tr, 200, nil
					}
				}
			}
			return protocol.TurnTrace{SessionID: sid, TurnID: prev.turn}, 202, nil
		}
	}
	if broker.activeTurn != "" {
		broker.mu.Unlock()
		return protocol.TurnTrace{}, http.StatusConflict, fmt.Errorf("session %s is currently running a turn", sid)
	}
	s.turnsMu.Lock()
	if s.lifetime.Err() != nil {
		s.turnsMu.Unlock()
		broker.mu.Unlock()
		return protocol.TurnTrace{}, http.StatusServiceUnavailable, fmt.Errorf("server is shutting down")
	}
	s.turns.Add(1)
	s.turnsMu.Unlock()
	turnID := cmp.Or(job.Run.TurnID, uuid.New().String())
	parent := ctx
	if !wait {
		parent = context.Background()
	}
	runCtx, cancel := context.WithCancel(parent)
	stopOnShutdown := context.AfterFunc(s.lifetime, cancel)
	release := func() {
		stopOnShutdown()
		cancel()
		s.turns.Done()
	}
	broker.activeTurn = turnID
	broker.cancel = cancel
	runRecord := protocol.TurnRun{TurnID: turnID, SessionID: sid, Status: protocol.TurnRunRunning, CreatedAt: time.Now().UTC()}
	title := []rune(prompt)
	_, persistErr := s.rt.Engine.EnsureSession(ctx, sid, string(title[:min(len(title), 60)]), "", "")
	if recovering {
		runRecord = job.Run
	} else if persistErr == nil {
		job.Run = runRecord
		job.Mode = s.rt.Policy.SessionMode(sid)
		job.Provider, job.Model = s.rt.Engine.SessionModel(sid)
		if s.jobs != nil {
			persistErr = s.jobs.Enqueue(ctx, job)
		} else {
			persistErr = s.rt.Store.SaveTurnRun(ctx, runRecord)
			if persistErr == nil && job.Key != "" {
				s.keyMu.Lock()
				if s.keys[sid] == nil {
					s.keys[sid] = map[string]requestKey{}
				}
				s.keys[sid][job.Key] = requestKey{turnID, job.Digest}
				s.keyMu.Unlock()
			}
		}
	}
	if err := persistErr; err != nil {
		defer release()
		broker.activeTurn = ""
		broker.cancel = nil
		broker.mu.Unlock()
		if errors.Is(err, store.ErrJobBusy) {
			return protocol.TurnTrace{}, 409, err
		}
		msg, _ := s.rt.Redactor.RedactString(err.Error())
		slog.Error("persist accepted run", "session_id", sid, "turn_id", turnID, "error", msg)
		return protocol.TurnTrace{}, http.StatusInternalServerError, fmt.Errorf("could not persist the run")
	}

	broker.mu.Unlock()
	approvalHook := protocol.ApprovalHookFunc(func(aCtx context.Context, req protocol.ApprovalRequest) (decision protocol.ApprovalDecision, err error) {
		ch := make(chan protocol.ApprovalDecision)
		s.approvalsMu.Lock()
		s.approvals[req.ID] = pendingReply[protocol.ApprovalDecision]{sid, ch, aCtx.Done()}
		s.approvalsMu.Unlock()
		broker.publishPending(req.ID, protocol.Event{
			SessionID: sid,
			TurnID:    req.TurnID,
			Type:      protocol.EventApprovalRequired,
			Payload: s.rt.Redactor.RedactMap(map[string]any{
				"approval_id": req.ID, "tool_name": req.ToolName, "risk_level": req.RiskLevel,
				"summary": req.Summary, "diff": req.Diff, "args": req.Args,
			}),
		})
		defer func() {
			s.approvalsMu.Lock()
			delete(s.approvals, req.ID)
			s.approvalsMu.Unlock()
			broker.resolvePending(req.ID, protocol.Event{
				SessionID: sid, TurnID: req.TurnID, Type: protocol.EventApprovalResolved,
				Payload: map[string]any{"approval_id": req.ID, "approved": err == nil && decision.Approved, "always": decision.AlwaysAllow},
			})
		}()
		select {
		case <-aCtx.Done():
			return protocol.ApprovalDecision{Approved: false, Reason: "timeout/cancelled"}, aCtx.Err()
		case dec := <-ch:
			return dec, nil
		}
	})

	askHook := protocol.AskHookFunc(func(aCtx context.Context, req protocol.AskRequest) (protocol.AskResponse, error) {
		ch := make(chan protocol.AskResponse)
		s.asksMu.Lock()
		s.asks[req.ID] = pendingReply[protocol.AskResponse]{sid, ch, aCtx.Done()}
		s.asksMu.Unlock()
		defer func() {
			s.asksMu.Lock()
			delete(s.asks, req.ID)
			s.asksMu.Unlock()
			broker.resolvePending(req.ID, protocol.Event{
				SessionID: sid, TurnID: turnID, Type: protocol.EventAskResolved, Payload: map[string]any{"ask_id": req.ID},
			})
		}()
		broker.publishPending(req.ID, protocol.Event{
			SessionID: sid,
			TurnID:    turnID, Type: protocol.EventAskRequired,
			Payload: s.rt.Redactor.RedactMap(map[string]any{"ask_id": req.ID, "question": req.Question, "options": req.Options}),
		})
		select {
		case <-aCtx.Done():
			return protocol.AskResponse{}, aCtx.Err()
		case ans := <-ch:
			return ans, nil
		}
	})

	execute := func(owner string) (protocol.TurnTrace, error) {
		var done protocol.Event
		trace, err := s.rt.RunTurn(runCtx, engine.TurnInput{
			SessionID:    sid,
			TurnID:       turnID,
			OutputSchema: job.Schema, Prompt: prompt, Model: job.Model, ExpectedProvider: job.Provider, ApprovalMode: job.Mode,
			ApprovalHook: approvalHook,
			AskHook:      askHook,
		}, func(ev protocol.Event) {
			// Publish interaction events from the hooks after their reply channels exist.
			switch ev.Type {
			case protocol.EventApprovalRequired, protocol.EventApprovalResolved:
			case protocol.EventDone:
				done = ev
			default:
				broker.publish(ev)
			}
		})
		if done.Type == "" {
			done = protocol.Event{
				SessionID: sid, TurnID: turnID, Type: protocol.EventDone,
				Payload: map[string]any{"stop_reason": "error", "trace_persisted": false},
			}
			if runCtx.Err() != nil {
				done.Payload["stop_reason"] = "cancelled"
			}
			if err != nil {
				msg, _ := s.rt.Redactor.RedactString(err.Error())
				done.Payload["error"] = msg
			}
		}
		runRecord.Status = protocol.TurnRunFinished
		reason, _ := done.Payload["stop_reason"].(string)
		runRecord.StopReason = protocol.StopReason(reason)
		runRecord.FinishedAt = time.Now().UTC()
		saveCtx, stop := context.WithTimeout(context.WithoutCancel(runCtx), 5*time.Second)
		var saveErr error
		if s.jobs != nil {
			saveErr = s.jobs.FinishJob(saveCtx, runRecord, owner)
		} else {
			saveErr = s.rt.Store.SaveTurnRun(saveCtx, runRecord)
		}
		stop()
		done.Payload["run_persisted"] = saveErr == nil
		if saveErr != nil {
			msg, _ := s.rt.Redactor.RedactString(saveErr.Error())
			slog.Error("persist terminal run", "session_id", sid, "turn_id", turnID, "error", msg)
			if err == nil {
				err = fmt.Errorf("could not persist the terminal run")
			}
		}
		broker.mu.Lock()
		broker.activeTurn = ""
		broker.cancel = nil
		broker.publishLocked(done)
		broker.mu.Unlock()
		return trace, err
	}

	run := func() (protocol.TurnTrace, error) {
		defer release()
		select {
		case s.workers <- struct{}{}:
			defer func() { <-s.workers }()
		case <-runCtx.Done():
		}
		trace, err := s.worker(runCtx, job, cancel, execute)
		if err != nil {
			broker.mu.Lock()
			if broker.activeTurn == turnID {
				broker.cancel = nil
				broker.activeTurn = ""
			}
			broker.mu.Unlock()
		}
		return trace, err
	}
	if wait {
		trace, err := run()
		if err != nil {
			return trace, http.StatusInternalServerError, err
		}
		return trace, http.StatusOK, nil
	}

	go func() {
		_, _ = run()
	}()
	return protocol.TurnTrace{SessionID: sid, TurnID: turnID}, http.StatusAccepted, nil
}

func (s *Server) handlePrompt(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	var body struct {
		Prompt string `json:"prompt"`
		Wait   bool   `json:"wait"`
		Schema any    `json:"output_schema"`
	}
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	schema := engine.SchemaText(body.Schema)
	if _, err := engine.ResolveSchema(schema); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	trace, status, err := s.startTurn(r.Context(), store.Job{Schema: schema, Run: protocol.TurnRun{SessionID: sid}, Prompt: body.Prompt, Key: r.Header.Get("Idempotency-Key")}, body.Wait)
	if err != nil {
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, status, map[string]any{"session_id": sid, "trace": trace})
}

func (s *Server) handleSteer(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	var body struct {
		Instruction string `json:"instruction"`
	}
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.rt.Engine.QueueSteer(r.Context(), sid, body.Instruction); err != nil {
		writeJSON(w, 409, map[string]string{"error": "could not queue steer"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	ok := s.cancelTurn(sid)
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": ok})
}

func (s *Server) cancelTurn(sid string) bool {
	s.brokersMu.Lock()
	broker := s.brokers[sid]
	s.brokersMu.Unlock()
	if broker != nil {
		broker.mu.Lock()
		cancel := broker.cancel
		broker.mu.Unlock()
		if cancel != nil {
			cancel()
			return true
		}
	}
	return s.rt.Engine.Cancel(sid)
}

func (s *Server) handleCompact(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	head, err := s.rt.Engine.Compact(r.Context(), sid, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"head_event_id": head})
}

func (s *Server) handleFork(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	var body struct {
		MessageID string `json:"message_id"`
		Title     string `json:"title"`
	}
	if r.ContentLength != 0 {
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
			return
		}
	}
	forked, err := s.rt.Engine.Fork(r.Context(), sid, body.MessageID, body.Title)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, forked)
}

func (s *Server) handleRewind(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	var body struct {
		MessageID string `json:"message_id"`
	}
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	n, err := s.rt.Engine.Rewind(r.Context(), sid, body.MessageID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "restored_files": n})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"restored_files": n})
}

func (s *Server) handleApproval(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var dec protocol.ApprovalDecision
	if err := json.UnmarshalRead(r.Body, &dec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if !deliver(&s.approvalsMu, s.approvals, id, "", dec) {
		writeJSON(w, 409, map[string]string{"error": "interaction no longer pending"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAsk(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var resp protocol.AskResponse
	if err := json.UnmarshalRead(r.Body, &resp); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if !deliver(&s.asksMu, s.asks, id, "", resp) {
		writeJSON(w, 409, map[string]string{"error": "interaction no longer pending"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	_, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	var lastSeq int64
	if hdr := r.Header.Get("Last-Event-ID"); hdr != "" {
		var err error
		lastSeq, err = strconv.ParseInt(hdr, 10, 64)
		if err != nil || lastSeq < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid Last-Event-ID"})
			return
		}
	}
	broker := s.brokerFor(sid)
	ch, replay, resync, _, unsub := broker.subscribe(lastSeq)
	defer unsub()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	deadline := http.NewResponseController(w)

	flush := func(data string) bool {
		_ = deadline.SetWriteDeadline(time.Now().Add(5 * time.Second))
		defer deadline.SetWriteDeadline(time.Time{})
		if _, err := io.WriteString(w, data); err != nil {
			return false
		}
		return deadline.Flush() == nil
	}
	writeEvent := func(ev protocol.Event) bool {
		b, err := json.Marshal(ev)
		if err != nil {
			return true
		}
		return flush(fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, b))
	}

	if resync {
		data, _ := json.Marshal(map[string]string{"type": "resync_required", "session_id": sid})
		if !flush(fmt.Sprintf("event: resync_required\ndata: %s\n\n", data)) {
			return
		}
	}
	for _, ev := range replay {
		if !writeEvent(ev) {
			return
		}
	}

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.lifetime.Done():
			return
		case <-heartbeat.C:
			if !flush(": ping\n\n") {
				return
			}
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if !writeEvent(ev) {
				return
			}
		}
	}
}

// handleWS provides a real-time bidirectional WebSocket for Web Terminal Chat.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	lastSeq := int64(0)
	if cursor := r.URL.Query().Get("last_seq"); cursor != "" {
		var err error
		lastSeq, err = strconv.ParseInt(cursor, 10, 64)
		if err != nil || lastSeq < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid last_seq"})
			return
		}
	}
	if _, err := s.rt.Store.GetSession(r.Context(), sid); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found"})
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	stopOnShutdown := context.AfterFunc(s.lifetime, func() { _ = conn.CloseNow() })
	defer stopOnShutdown()

	ctx := r.Context()
	broker := s.brokerFor(sid)
	ch, replay, resync, state, unsub := broker.subscribe(lastSeq)
	defer unsub()
	if !state.Busy {
		if run, err := s.getTurnRun(ctx, sid, ""); err == nil {
			state.LatestRun = &run
		}
	}

	sendJSON := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return conn.Write(writeCtx, websocket.MessageText, b)
	}

	// Stream engine events to browser.
	go func() {
		defer conn.CloseNow()
		if resync {
			if sendJSON(map[string]any{"type": "resync_required", "session_id": sid}) != nil {
				return
			}
		}
		for _, ev := range replay {
			if sendJSON(ev) != nil {
				return
			}
		}
		if sendJSON(map[string]any{"type": "session_state", "session_id": sid, "payload": state}) != nil {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					_ = conn.Close(websocket.StatusTryAgainLater, "slow consumer; reconnect to resume")
					return
				}
				if sendJSON(ev) != nil {
					return
				}
			}
		}
	}()

	// Read browser commands (prompt, steer, cancel, approval, ask).
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var cmd struct {
			Type        string `json:"type"`
			Prompt      string `json:"prompt"`
			Instruction string `json:"instruction"`
			ApprovalID  string `json:"approval_id"`
			Approved    bool   `json:"approved"`
			Always      bool   `json:"always"`
			AskID       string `json:"ask_id"`
			Answer      string `json:"answer"`
		}
		if err := json.Unmarshal(data, &cmd); err != nil {
			continue
		}
		if !s.rate.allow(cmd.Type == "prompt") {
			_ = conn.Close(websocket.StatusPolicyViolation, "rate limit exceeded")
			return
		}
		switch cmd.Type {
		case "prompt":
			if _, status, err := s.startTurn(ctx, store.Job{Run: protocol.TurnRun{SessionID: sid}, Prompt: cmd.Prompt}, false); err != nil && status == http.StatusConflict {
				if err := s.rt.Engine.QueueSteer(ctx, sid, cmd.Prompt); err != nil {
					_ = sendJSON(map[string]any{"type": "command_error", "error": "steer rejected"})
				}
			}
		case "steer":
			if err := s.rt.Engine.QueueSteer(ctx, sid, cmd.Instruction); err != nil {
				_ = sendJSON(map[string]any{"type": "command_error", "error": "steer rejected"})
			}
		case "cancel":
			s.cancelTurn(sid)
		case "approval":
			if !deliver(&s.approvalsMu, s.approvals, cmd.ApprovalID, sid, protocol.ApprovalDecision{Approved: cmd.Approved, AlwaysAllow: cmd.Always}) {
				_ = sendJSON(map[string]any{"type": "command_error", "error": "approval no longer pending"})
			}
		case "ask":
			if !deliver(&s.asksMu, s.asks, cmd.AskID, sid, protocol.AskResponse{Answer: cmd.Answer}) {
				_ = sendJSON(map[string]any{"type": "command_error", "error": "question no longer pending"})
			}
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		slog.Error("encode HTTP response", "error", err)
		status = http.StatusInternalServerError
		b = []byte(`{"error":"response encoding failed"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
