package httpapi

import (
	"context"
	"net/http"
	"os"
	"time"
)

func (s *Server) probes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if !s.ready(ctx) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
}

func (s *Server) ready(ctx context.Context) bool {
	if s.lifetime.Err() != nil || s.rt.Engine == nil || s.rt.Store == nil {
		return false
	}
	if db, ok := s.rt.Store.(interface{ Ping(context.Context) error }); ok && db.Ping(ctx) != nil {
		return false
	}
	if s.rt.MCP != nil && !s.rt.MCP.RequiredReady(ctx) {
		return false
	}
	if s.rt.Config.Workspace == "" {
		return false
	}
	f, err := os.CreateTemp(s.rt.Config.Workspace, ".goru-ready-*")
	if err != nil {
		return false
	}
	closeErr := f.Close()
	return os.Remove(f.Name()) == nil && closeErr == nil && ctx.Err() == nil && s.lifetime.Err() == nil
}
