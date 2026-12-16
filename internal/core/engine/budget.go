package engine

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/zhimoe/mote/internal/llm"
)

// TurnBudget controls a root turn and all its descendants, even when a child
// outlives its parent. Each turn still owns its trace and event callbacks.
type TurnBudget struct {
	slots     chan struct{}
	request   chan struct{}
	limit     float64
	spent     float64 // accessed only while holding request
	exhausted atomic.Bool
}

type budgetKey struct{}

func newTurnBudget(limit float64, agents int) *TurnBudget {
	b := &TurnBudget{limit: limit, slots: make(chan struct{}, agents)}
	if limit > 0 {
		b.request = make(chan struct{}, 1)
	}
	return b
}

// NewTurnBudget creates a root budget for work resumed without an active parent turn.
func NewTurnBudget(limit float64, agents int) *TurnBudget {
	return newTurnBudget(limit, agents)
}

func (s *TurnState) Budget() *TurnBudget { return s.budget }
func (b *TurnBudget) Exhausted() bool    { return b.exhausted.Load() }

// WithBudget propagates only the shared limits into a detached context.
func (b *TurnBudget) WithBudget(ctx context.Context) context.Context {
	return context.WithValue(ctx, budgetKey{}, b)
}

// TrySubagent must not block: a synchronous parent could hold the last slot.
func (b *TurnBudget) TrySubagent() (release func(), ok bool) {
	select {
	case b.slots <- struct{}{}:
		return func() { <-b.slots }, true
	default:
		return nil, false
	}
}

var errCostLimit = errors.New("turn cost limit reached")

// Until the provider returns its actual cost, reserve all remaining credit.
// Do not hold the reservation during tool execution or delegation.
func (b *TurnBudget) stream(ctx context.Context, p llm.Provider, req llm.Request, emit func(llm.Delta)) (llm.Response, error) {
	if b == nil || b.request == nil {
		return p.Stream(ctx, req, emit)
	}
	select {
	case <-ctx.Done():
		return llm.Response{}, ctx.Err()
	case b.request <- struct{}{}:
	}
	defer func() { <-b.request }()
	if err := ctx.Err(); err != nil {
		return llm.Response{}, err
	}
	if b.exhausted.Load() {
		return llm.Response{}, errCostLimit
	}
	resp, err := p.Stream(ctx, req, emit)
	if resp.Usage.CostUSD > 0 {
		b.spent += resp.Usage.CostUSD
		if b.spent >= b.limit {
			b.exhausted.Store(true)
		}
	}
	return resp, err
}
