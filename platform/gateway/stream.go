package gateway

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

func (s *Server) recordInteraction(parent context.Context, wid, sid, userID, id, kind string) {
	if id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*time.Second)
	defer cancel()
	_ = s.store.UpsertInteraction(ctx, Interaction{ID: id, WorkspaceID: wid, SessionID: sid, UserID: userID, Kind: kind, CreatedAt: s.now().UTC()})
}

func (s *Server) clearInteraction(parent context.Context, wid, id string) {
	if id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*time.Second)
	defer cancel()
	_ = s.store.DeleteInteraction(ctx, wid, id)
}

func payloadString(ev map[string]any, key string) string {
	if ev == nil {
		return ""
	}
	if payload, ok := ev["payload"].(map[string]any); ok {
		if v, ok := payload[key].(string); ok {
			return v
		}
	}
	return ""
}

func (s *Server) trackSSEEvent(r *http.Request, wid, sid, userID, eventName, data string) {
	if strings.TrimSpace(data) == "" {
		return
	}
	var ev struct {
		Type    string         `json:"type"`
		Payload map[string]any `json:"payload"`
	}
	if err := unmarshalJSON([]byte(data), &ev); err != nil {
		return
	}
	eventType := ev.Type
	if eventType == "" {
		eventType = eventName
	}
	flat := map[string]any{"payload": ev.Payload}
	switch eventType {
	case "approval_required":
		s.recordInteraction(r.Context(), wid, sid, userID, payloadString(flat, "approval_id"), "approval")
	case "approval_resolved":
		s.clearInteraction(r.Context(), wid, payloadString(flat, "approval_id"))
	case "ask_required":
		s.recordInteraction(r.Context(), wid, sid, userID, payloadString(flat, "ask_id"), "ask")
	case "ask_resolved":
		s.clearInteraction(r.Context(), wid, payloadString(flat, "ask_id"))
	case "done":
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
		defer cancel()
		_ = s.store.DeleteInteractionsBySession(ctx, wid, sid)
	}
}

func (s *Server) handleSessionEvents(w http.ResponseWriter, r *http.Request) {
	ws, rec, _, apiE := s.sessionAccess(r, r.PathValue("wid"), r.PathValue("sid"), RoleViewer)
	if apiE != nil {
		writeError(w, apiE.Status, apiE.Code, apiE.Message)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming_unsupported", "streaming unsupported")
		return
	}
	resp, err := s.callWorker(r, ws, http.MethodGet, workerSessionPath(rec.ID, "/events"), nil, forwardedHeaders(r))
	if err != nil {
		writeError(w, http.StatusBadGateway, "worker_error", "workspace worker unavailable")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		copyWorkerResponse(w, resp)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	reader := bufio.NewReaderSize(resp.Body, 64*1024)
	var eventName string
	var dataLines []string
	userID := currentPrincipal(r).User.ID
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			if _, err := io.WriteString(w, line); err != nil {
				return
			}
			flusher.Flush()
			trimmed := strings.TrimRight(line, "\r\n")
			switch {
			case trimmed == "":
				s.trackSSEEvent(r, ws.ID, rec.ID, userID, eventName, strings.Join(dataLines, "\n"))
				eventName = ""
				dataLines = dataLines[:0]
			case strings.HasPrefix(trimmed, "event:"):
				eventName = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
			case strings.HasPrefix(trimmed, "data:"):
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(trimmed, "data:")))
			}
		}
		if readErr != nil {
			return
		}
	}
}

func (s *Server) handleWorkerState(w http.ResponseWriter, r *http.Request) {
	ws, rec, _, apiE := s.sessionAccess(r, r.PathValue("wid"), r.PathValue("sid"), RoleViewer)
	if apiE != nil {
		writeError(w, apiE.Status, apiE.Code, apiE.Message)
		return
	}
	resp, err := s.callWorker(r, ws, http.MethodGet, workerSessionPath(rec.ID, "/state"), nil, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "worker_error", "workspace worker unavailable")
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		writeError(w, http.StatusBadGateway, "worker_error", "could not read worker response")
		return
	}
	if resp.StatusCode != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(body)
		return
	}
	var state struct {
		PendingApprovals []struct {
			Payload map[string]any `json:"payload"`
		} `json:"pending_approvals"`
		PendingAsks []struct {
			Payload map[string]any `json:"payload"`
		} `json:"pending_asks"`
	}
	userID := currentPrincipal(r).User.ID
	if err := unmarshalJSON(body, &state); err == nil {
		for _, ev := range state.PendingApprovals {
			if id, _ := ev.Payload["approval_id"].(string); id != "" {
				s.recordInteraction(r.Context(), ws.ID, rec.ID, userID, id, "approval")
			}
		}
		for _, ev := range state.PendingAsks {
			if id, _ := ev.Payload["ask_id"].(string); id != "" {
				s.recordInteraction(r.Context(), ws.ID, rec.ID, userID, id, "ask")
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) handleApprovalProxy(w http.ResponseWriter, r *http.Request) {
	s.handleInteractionProxy(w, r, "approval", "approvals")
}

func (s *Server) handleAskProxy(w http.ResponseWriter, r *http.Request) {
	s.handleInteractionProxy(w, r, "ask", "asks")
}

func (s *Server) handleInteractionProxy(w http.ResponseWriter, r *http.Request, kind, workerSegment string) {
	wid, id := r.PathValue("wid"), r.PathValue("id")
	ws, _, apiE := s.workspaceAccess(r, wid, RoleMember)
	if apiE != nil {
		writeError(w, apiE.Status, apiE.Code, apiE.Message)
		return
	}
	interaction, err := s.store.GetInteraction(r.Context(), wid, id)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "interaction_not_found", "interaction not found or not observed for this session")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load interaction ownership")
		return
	}
	if interaction.Kind != kind || interaction.UserID != currentPrincipal(r).User.ID {
		// Never confirm the existence of another user's interaction.
		writeError(w, http.StatusNotFound, "interaction_not_found", "interaction not found or not observed for this session")
		return
	}
	body, apiE := readBodyLimited(w, r, 1<<20)
	if apiE != nil {
		writeError(w, apiE.Status, apiE.Code, apiE.Message)
		return
	}
	resp, err := s.callWorker(r, ws, http.MethodPost, "/"+workerSegment+"/"+id, body, forwardedHeaders(r))
	if err != nil {
		writeError(w, http.StatusBadGateway, "worker_error", "workspace worker unavailable")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		s.clearInteraction(r.Context(), wid, id)
	}
	copyWorkerResponse(w, resp)
}
