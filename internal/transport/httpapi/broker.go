package httpapi

import (
	"github.com/zhimoe/goru/internal/core/sessionbus"
	"github.com/zhimoe/goru/internal/protocol"
)

type sessionState = sessionbus.State
type turnSummary = sessionbus.TurnSummary

type sessionBroker struct {
	*sessionbus.Session
}

func newSessionBroker() *sessionBroker {
	return &sessionBroker{Session: sessionbus.NewSession(nil, "")}
}

func (b *sessionBroker) publish(ev protocol.Event) {
	b.Publish(ev)
}

func (b *sessionBroker) publishPending(id string, ev protocol.Event) {
	b.PublishPending(id, ev)
}

func (b *sessionBroker) resolvePending(id string, ev protocol.Event) {
	b.ResolvePending(id, ev)
}

func (b *sessionBroker) state() sessionState {
	return b.State()
}

func (b *sessionBroker) subscribe(lastSeq int64) (chan protocol.Event, []protocol.Event, bool, sessionState, func()) {
	return b.Subscribe(lastSeq)
}
