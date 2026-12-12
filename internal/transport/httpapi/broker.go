package httpapi

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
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
