package httpapi

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"uuid"

	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
)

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

func (s *Server) handlePrompt(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	var body struct {
		Prompt string                     `json:"prompt"`
		Wait   bool                       `json:"wait"`
		Schema any                        `json:"output_schema"`
		Images []protocol.ImageAttachment `json:"images"`
	}
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if len(body.Images) > 4 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at most 4 images are supported"})
		return
	}
	for _, img := range body.Images {
		if !strings.HasPrefix(img.MIMEType, "image/") || strings.TrimSpace(img.Data) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "each image needs image/* mime_type and base64 data"})
			return
		}
	}
	schema := engine.SchemaText(body.Schema)
	if _, err := engine.ResolveSchema(schema); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	trace, status, err := s.startTurn(r.Context(), store.Job{Schema: schema, Run: protocol.TurnRun{SessionID: sid}, Prompt: body.Prompt, Images: body.Images, Key: r.Header.Get("Idempotency-Key")}, body.Wait)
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
