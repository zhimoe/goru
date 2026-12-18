package httpapi

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/store"
)

var requestIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,128}$`)

func (s *Server) requestID(value string) string {
	if requestIDPattern.MatchString(value) && s.safeLabel(value) == value {
		return value
	}
	return uuid.New().String()
}

func (s *Server) safeLabel(value string) string {
	if s.rt.Redactor != nil {
		value, _ = s.rt.Redactor.RedactString(value)
	}
	return value
}

func (s *Server) logTurn(job store.Job, message string, attrs ...any) {
	s.logger.With("request_id", s.safeLabel(job.RequestID), "session_id", s.safeLabel(job.Run.SessionID), "turn_id", job.Run.TurnID).Info(message, attrs...)
}

type serverMetrics struct {
	active   atomic.Int64
	mu       sync.Mutex
	requests map[string]modelTotals
	tools    map[string]int64
}
type modelTotals struct {
	count   int64
	elapsed time.Duration
	usage   protocol.Usage
}

func (s *Server) observeRequest(provider, model string, elapsed time.Duration, usage protocol.Usage) {
	labels := fmt.Sprintf("provider=%q,model=%q", s.safeLabel(provider), s.safeLabel(model))
	m := &s.metrics
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.requests == nil {
		m.requests = make(map[string]modelTotals)
	}
	if _, ok := m.requests[labels]; !ok && len(m.requests) >= 256 {
		labels = `provider="other",model="other"`
	}
	t := m.requests[labels]
	t.count++
	t.elapsed += elapsed
	t.usage.Add(usage)
	m.requests[labels] = t
}

func (s *Server) observeTools(tools []protocol.ToolTrace) {
	m := &s.metrics
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tools == nil {
		m.tools = make(map[string]int64)
	}
	for _, tool := range tools {
		labels := fmt.Sprintf("tool=%q,status=%q", s.safeLabel(tool.ToolName), tool.Status)
		if _, ok := m.tools[labels]; !ok && len(m.tools) >= 1024 {
			labels = `tool="other",status="other"`
		}
		m.tools[labels]++
	}
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	q, ok := s.rt.Store.(interface {
		QueueDepth(context.Context) (int, error)
	})
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	depth, err := q.QueueDepth(r.Context())
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	m := &s.metrics
	m.mu.Lock()
	requests, tools := maps.Clone(m.requests), maps.Clone(m.tools)
	m.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "# TYPE mote_active_turns gauge\nmote_active_turns %d\n# TYPE mote_queue_depth gauge\nmote_queue_depth %d\n", m.active.Load(), depth)
	if s.rt.Auditor != nil {
		fmt.Fprintf(&b, "# TYPE mote_audit_failures_total counter\nmote_audit_failures_total %d\n", s.rt.Auditor.FailureCount())
	}
	keys := slices.Sorted(maps.Keys(requests))
	b.WriteString("# TYPE mote_llm_request_duration_seconds summary\n")
	for _, labels := range keys {
		t := requests[labels]
		fmt.Fprintf(&b, "mote_llm_request_duration_seconds_count{%s} %d\nmote_llm_request_duration_seconds_sum{%s} %g\n", labels, t.count, labels, t.elapsed.Seconds())
	}
	b.WriteString("# TYPE mote_llm_tokens_total counter\n")
	for _, labels := range keys {
		u := requests[labels].usage
		for _, v := range []struct {
			name  string
			count int
		}{{"input", u.InputTokens}, {"output", u.OutputTokens}, {"cache_read", u.CacheReadTokens}, {"cache_write", u.CacheWriteTokens}, {"reasoning", u.ReasoningTokens}} {
			fmt.Fprintf(&b, "mote_llm_tokens_total{%s,type=%q} %d\n", labels, v.name, v.count)
		}
	}
	b.WriteString("# TYPE mote_tool_calls_total counter\n")
	for _, labels := range slices.Sorted(maps.Keys(tools)) {
		fmt.Fprintf(&b, "mote_tool_calls_total{%s} %d\n", labels, tools[labels])
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}
