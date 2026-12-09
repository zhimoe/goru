package agent

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"github.com/zhimoe/aglet/internal/textutil"
)

// emitterHub serializes events from the model loop, parallel tool callbacks,
// hooks, and subagents into a single sink.
type emitterHub struct {
	mu      sync.Mutex
	sink    Emitter
	pending []string
}

func newEmitterHub() *emitterHub { return &emitterHub{} }

// SetSink installs an event sink and drains notices queued before it existed.
func (h *emitterHub) SetSink(sink Emitter) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sink = sink
	if sink == nil {
		return
	}
	pending := h.pending
	h.pending = nil
	for _, text := range pending {
		sink(Event{Type: EventNotice, Text: text})
	}
}

// Emit sends an event to the current sink. Notices are queued when no sink is
// installed; other events are dropped.
func (h *emitterHub) Emit(ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sink != nil {
		h.sink(ev)
		return
	}
	if ev.Type == EventNotice && len(h.pending) < 100 && ev.Text != "" {
		h.pending = append(h.pending, ev.Text)
	}
}

// Notice emits a notice event.
func (h *emitterHub) Notice(text string) {
	if text == "" {
		return
	}
	h.Emit(Event{Type: EventNotice, Text: text})
}

// drainNotices is used when the TUI is ready to display startup warnings.
func (h *emitterHub) drainNotices() []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	events := make([]Event, 0, len(h.pending))
	for _, message := range h.pending {
		events = append(events, Event{Type: EventNotice, Text: message})
	}
	h.pending = nil
	return events
}

type noticeLogger struct {
	slog.Handler
	hub *emitterHub
}

func (h noticeLogger) Handle(ctx context.Context, record slog.Record) error {
	if record.Level >= slog.LevelWarn {
		var message strings.Builder
		message.WriteString(record.Message)
		record.Attrs(func(attr slog.Attr) bool {
			if attr.Key == "server" || attr.Key == "error" || attr.Key == "detail" {
				message.WriteString(" · ")
				message.WriteString(attr.Value.String())
			}
			return true
		})
		h.hub.Notice(textutil.ClipBytes(message.String(), 4096, "..."))
	}
	return h.Handler.Handle(ctx, record)
}

func (h noticeLogger) WithAttrs(attrs []slog.Attr) slog.Handler {
	return noticeLogger{Handler: h.Handler.WithAttrs(attrs), hub: h.hub}
}

func (h noticeLogger) WithGroup(name string) slog.Handler {
	return noticeLogger{Handler: h.Handler.WithGroup(name), hub: h.hub}
}
