package httpapi

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"

	"github.com/zhimoe/mote/internal/core/runtime"
	"github.com/zhimoe/mote/internal/store"
)

func (s *Server) fileRoutes(mux *http.ServeMux) {
	if s.bearerToken == "" || !s.rt.FilesEnabled() {
		return
	}
	mux.HandleFunc("POST /api/v1/sessions/{id}/uploads/register", s.auth(s.handleRegister))
	mux.HandleFunc("POST /api/v1/sessions/{id}/uploads", s.auth(s.handleUpload))
	mux.HandleFunc("GET /api/v1/sessions/{id}/artifacts", s.auth(s.handleArtifacts))
	mux.HandleFunc("GET /api/v1/sessions/{id}/artifacts/{artifact}", s.auth(s.handleDownload))
}

func fileError(w http.ResponseWriter, err error) {
	status, msg := http.StatusInternalServerError, "file operation failed"
	switch {
	case errors.Is(err, store.ErrNotFound):
		status, msg = http.StatusNotFound, "session or artifact not found"
	case errors.Is(err, os.ErrPermission):
		status, msg = http.StatusForbidden, "uploads disabled"
	case errors.Is(err, runtime.ErrUploadSize):
		status, msg = http.StatusRequestEntityTooLarge, err.Error()
	case errors.Is(err, runtime.ErrInvalidInput), errors.Is(err, runtime.ErrInvalidFilename):
		status, msg = http.StatusBadRequest, err.Error()
	case errors.Is(err, store.ErrArtifactLimit):
		status, msg = http.StatusConflict, err.Error()
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(s.rt.Config.Files.MaxUploadBytes)))
	if err != nil {
		if _, large := errors.AsType[*http.MaxBytesError](err); large {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("upload exceeds %d bytes", s.rt.Config.Files.MaxUploadBytes)})
		} else {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid upload"})
		}
		return
	}
	a, err := s.rt.Upload(r.Context(), r.PathValue("id"), r.URL.Query().Get("name"), data)
	if err != nil {
		fileError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

func (s *Server) handleArtifacts(w http.ResponseWriter, r *http.Request) {
	items, err := s.rt.Store.ListArtifacts(r.Context(), r.PathValue("id"))
	if err != nil {
		fileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": items})
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	a, data, err := s.rt.Store.GetArtifact(r.Context(), r.PathValue("id"), r.PathValue("artifact"))
	if err != nil {
		fileError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Name}))
	w.Header().Set("ETag", `"`+a.SHA256+`"`)
	_, _ = w.Write(data)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	}
	if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 4096), &body, json.RejectUnknownMembers(true)); err != nil {
		fileError(w, runtime.ErrInvalidInput)
		return
	}
	a, err := s.rt.RegisterInput(r.Context(), r.PathValue("id"), body.Path, body.SHA256)
	if err != nil {
		fileError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}
