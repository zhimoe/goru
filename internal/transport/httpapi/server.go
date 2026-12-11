package httpapi

import (
	"cmp"
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/coder/websocket"
	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/protocol"
)

//go:embed webui.html
var webUIHTML []byte

const (
	ringBufferSize = 512
	subQueueSize   = 128
)

type sessionBroker struct {
	mu         sync.Mutex
	busy       bool
	maxRing    int
	subBufSize int
	evictedSeq int64
	ring       []protocol.Event
	subs       map[chan protocol.Event]struct{}
}

func newSessionBroker() *sessionBroker {
	return &sessionBroker{
		maxRing:    ringBufferSize,
		subBufSize: subQueueSize,
		subs:       make(map[chan protocol.Event]struct{}),
	}
}

func (b *sessionBroker) publish(ev protocol.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	limit := b.maxRing
	if limit <= 0 {
		limit = ringBufferSize
	}
	b.ring = append(b.ring, ev)
	if len(b.ring) > limit {
		evictCount := len(b.ring) - limit
		if lastEvicted := b.ring[evictCount-1].Seq; lastEvicted > b.evictedSeq {
			b.evictedSeq = lastEvicted
		}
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
}

func (b *sessionBroker) subscribe(lastSeq int64) (ch chan protocol.Event, replay []protocol.Event, resync bool, unsub func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	qSize := b.subBufSize
	if qSize <= 0 {
		qSize = subQueueSize
	}
	ch = make(chan protocol.Event, qSize)
	if lastSeq > 0 {
		if b.evictedSeq > 0 && lastSeq < b.evictedSeq {
			resync = true
		} else {
			for _, ev := range b.ring {
				if ev.Seq > lastSeq {
					replay = append(replay, ev)
				}
			}
		}
	}
	b.subs[ch] = struct{}{}
	return ch, replay, resync, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

// Server exposes the Goru Agent Kernel over HTTP + SSE + WebSocket and serves the embedded Web Terminal UI.
type Server struct {
	rt          *runtime.Runtime
	bearerToken string
	enableWebUI bool

	brokersMu sync.Mutex
	brokers   map[string]*sessionBroker

	approvalsMu sync.Mutex
	approvals   map[string]chan protocol.ApprovalDecision

	asksMu sync.Mutex
	asks   map[string]chan protocol.AskResponse
}

func NewServer(rt *runtime.Runtime, bearerToken string, enableWebUI bool) *Server {
	return &Server{
		rt:          rt,
		bearerToken: strings.TrimSpace(bearerToken),
		enableWebUI: enableWebUI,
		brokers:     make(map[string]*sessionBroker),
		approvals:   make(map[string]chan protocol.ApprovalDecision),
		asks:        make(map[string]chan protocol.AskResponse),
	}
}

func (s *Server) brokerFor(sessionID string) *sessionBroker {
	s.brokersMu.Lock()
	defer s.brokersMu.Unlock()
	b, ok := s.brokers[sessionID]
	if !ok {
		b = newSessionBroker()
		s.brokers[sessionID] = b
	}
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

	mux.HandleFunc("GET /api/v1/sessions", s.auth(s.handleListSessions))
	mux.HandleFunc("POST /api/v1/sessions", s.auth(s.handleCreateSession))
	mux.HandleFunc("GET /api/v1/sessions/{id}/messages", s.auth(s.handleListMessages))
	mux.HandleFunc("GET /api/v1/sessions/{id}/traces", s.auth(s.handleListTraces))
	mux.HandleFunc("POST /api/v1/sessions/{id}/prompt", s.auth(s.handlePrompt))
	mux.HandleFunc("POST /api/v1/sessions/{id}/steer", s.auth(s.handleSteer))
	mux.HandleFunc("POST /api/v1/sessions/{id}/cancel", s.auth(s.handleCancel))
	mux.HandleFunc("POST /api/v1/sessions/{id}/compact", s.auth(s.handleCompact))
	mux.HandleFunc("POST /api/v1/sessions/{id}/fork", s.auth(s.handleFork))
	mux.HandleFunc("POST /api/v1/sessions/{id}/rewind", s.auth(s.handleRewind))
	mux.HandleFunc("GET /api/v1/sessions/{id}/events", s.auth(s.handleSSE))
	mux.HandleFunc("GET /api/v1/sessions/{id}/ws", s.auth(s.handleWS))

	mux.HandleFunc("POST /api/v1/approvals/{id}", s.auth(s.handleApproval))
	mux.HandleFunc("POST /api/v1/asks/{id}", s.auth(s.handleAsk))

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
			if !ok || got == "" {
				got = r.URL.Query().Get("token")
			}
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.bearerToken)) != 1 {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
				return
			}
		}
		next(w, r)
	}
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
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.rt.SwitchModel(body.Provider, body.Model); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	p, m := s.rt.Engine.ActiveModel()
	writeJSON(w, http.StatusOK, map[string]any{"provider": p, "model": m})
}

func (s *Server) handleSetMode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"`
	}
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.rt.Policy.SetMode(body.Mode); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "mode": s.rt.Policy.Mode()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": s.rt.Policy.Mode()})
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
	_ = json.UnmarshalRead(r.Body, &body)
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
	msgs, err := s.rt.Store.ListBranch(r.Context(), sid, "")
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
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

func (s *Server) startTurn(ctx context.Context, sid, prompt string, wait bool) (protocol.TurnTrace, int, error) {
	broker := s.brokerFor(sid)
	broker.mu.Lock()
	if broker.busy {
		broker.mu.Unlock()
		return protocol.TurnTrace{}, http.StatusConflict, fmt.Errorf("session %s is currently running a turn", sid)
	}
	broker.busy = true
	broker.mu.Unlock()

	approvalHook := protocol.ApprovalHookFunc(func(aCtx context.Context, req protocol.ApprovalRequest) (protocol.ApprovalDecision, error) {
		ch := make(chan protocol.ApprovalDecision, 1)
		s.approvalsMu.Lock()
		s.approvals[req.ID] = ch
		s.approvalsMu.Unlock()
		defer func() {
			s.approvalsMu.Lock()
			delete(s.approvals, req.ID)
			s.approvalsMu.Unlock()
		}()
		select {
		case <-aCtx.Done():
			return protocol.ApprovalDecision{Approved: false, Reason: "timeout/cancelled"}, aCtx.Err()
		case dec := <-ch:
			return dec, nil
		}
	})

	askHook := protocol.AskHookFunc(func(aCtx context.Context, req protocol.AskRequest) (protocol.AskResponse, error) {
		ch := make(chan protocol.AskResponse, 1)
		s.asksMu.Lock()
		s.asks[req.ID] = ch
		s.asksMu.Unlock()
		defer func() {
			s.asksMu.Lock()
			delete(s.asks, req.ID)
			s.asksMu.Unlock()
		}()
		broker.publish(protocol.Event{
			ID:        uuid.New().String(),
			SessionID: sid,
			Timestamp: time.Now().UTC(),
			Type:      protocol.EventAskRequired,
			Payload:   map[string]any{"ask_id": req.ID, "question": req.Question, "options": req.Options},
		})
		select {
		case <-aCtx.Done():
			return protocol.AskResponse{}, aCtx.Err()
		case ans := <-ch:
			return ans, nil
		}
	})

	run := func(runCtx context.Context) (protocol.TurnTrace, error) {
		defer func() {
			broker.mu.Lock()
			broker.busy = false
			broker.mu.Unlock()
		}()
		return s.rt.RunTurn(runCtx, engine.TurnInput{
			SessionID:    sid,
			Prompt:       prompt,
			ApprovalHook: approvalHook,
			AskHook:      askHook,
		}, func(ev protocol.Event) {
			broker.publish(ev)
		})
	}

	if wait {
		trace, err := run(ctx)
		if err != nil {
			return trace, http.StatusInternalServerError, err
		}
		return trace, http.StatusOK, nil
	}

	go func() {
		_, _ = run(context.Background())
	}()
	return protocol.TurnTrace{SessionID: sid}, http.StatusAccepted, nil
}

func (s *Server) handlePrompt(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	var body struct {
		Prompt string `json:"prompt"`
		Wait   bool   `json:"wait"`
	}
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	trace, status, err := s.startTurn(r.Context(), sid, body.Prompt, body.Wait)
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
	s.rt.Engine.Steer(sid, body.Instruction)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	ok := s.rt.Engine.Cancel(sid)
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": ok})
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
	_ = json.UnmarshalRead(r.Body, &body)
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
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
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
	s.approvalsMu.Lock()
	ch, ok := s.approvals[id]
	s.approvalsMu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "approval not pending"})
		return
	}
	select {
	case ch <- dec:
	default:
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
	s.asksMu.Lock()
	ch, ok := s.asks[id]
	s.asksMu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "ask not pending"})
		return
	}
	select {
	case ch <- resp:
	default:
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	var lastSeq int64
	if hdr := r.Header.Get("Last-Event-ID"); hdr != "" {
		lastSeq, _ = strconv.ParseInt(hdr, 10, 64)
	}
	broker := s.brokerFor(sid)
	ch, replay, resync, unsub := broker.subscribe(lastSeq)
	defer unsub()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	writeEvent := func(ev protocol.Event) {
		b, err := json.Marshal(ev)
		if err != nil {
			return
		}
		fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, string(b))
		flusher.Flush()
	}

	if resync {
		fmt.Fprintf(w, "event: resync_required\ndata: {\"session_id\":%q}\n\n", sid)
		flusher.Flush()
	}
	for _, ev := range replay {
		writeEvent(ev)
	}

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			writeEvent(ev)
		}
	}
}

// handleWS provides a real-time bidirectional WebSocket for Web Terminal Chat.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()

	ctx := r.Context()
	broker := s.brokerFor(sid)
	ch, _, _, unsub := broker.subscribe(0)
	defer unsub()

	var writeMu sync.Mutex
	sendJSON := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.Write(ctx, websocket.MessageText, b)
	}

	// Stream engine events to browser.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					_ = conn.Close(websocket.StatusTryAgainLater, "slow consumer; reconnect to resume")
					return
				}
				_ = sendJSON(ev)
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
		switch cmd.Type {
		case "prompt":
			if _, status, err := s.startTurn(ctx, sid, cmd.Prompt, false); err != nil && status == http.StatusConflict {
				s.rt.Engine.Steer(sid, cmd.Prompt)
			}
		case "steer":
			s.rt.Engine.Steer(sid, cmd.Instruction)
		case "cancel":
			s.rt.Engine.Cancel(sid)
		case "approval":
			s.approvalsMu.Lock()
			ach, ok := s.approvals[cmd.ApprovalID]
			s.approvalsMu.Unlock()
			if ok {
				select {
				case ach <- protocol.ApprovalDecision{Approved: cmd.Approved, AlwaysAllow: cmd.Always}:
				default:
				}
			}
		case "ask":
			s.asksMu.Lock()
			qch, ok := s.asks[cmd.AskID]
			s.asksMu.Unlock()
			if ok {
				select {
				case qch <- protocol.AskResponse{Answer: cmd.Answer}:
				default:
				}
			}
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	b, _ := json.Marshal(v)
	_, _ = w.Write(b)
}
