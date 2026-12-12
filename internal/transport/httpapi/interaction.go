package httpapi

import (
	"encoding/json/v2"
	"net/http"

	"github.com/zhimoe/goru/internal/protocol"
)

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
