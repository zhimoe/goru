package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"os"

	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/store"
	"github.com/zhimoe/goru/internal/workspace"
)

func (s *Server) fileRoutes(mux *http.ServeMux) {
	if s.bearerToken == "" || !s.rt.FilesEnabled() {
		return
	}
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
	case errors.Is(err, runtime.ErrInvalidFilename):
		status, msg = http.StatusBadRequest, err.Error()
	case errors.Is(err, store.ErrArtifactLimit):
		status, msg = http.StatusConflict, err.Error()
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, workspace.MaxFileBytes))
	if err != nil {
		if _, large := errors.AsType[*http.MaxBytesError](err); large {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "upload exceeds 8 MiB"})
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
