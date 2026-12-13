package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/zhimoe/goru/internal/llm"
)

type failedRequest struct{ costlyProvider }

func (failedRequest) Stream(context.Context, llm.Request, func(llm.Delta)) (llm.Response, error) {
	return llm.Response{}, errors.New("provider unavailable")
}

func TestBudgetReservation(t *testing.T) {
	b := newTurnBudget(2, 1)
	ctx, cancel := context.WithCancel(t.Context())
	b.request <- struct{}{}
	cancel()
	if _, err := b.stream(ctx, costlyProvider{}, llm.Request{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	<-b.request
	if _, err := b.stream(t.Context(), failedRequest{}, llm.Request{}, nil); err == nil {
		t.Fatal("expected provider error")
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := b.stream(t.Context(), costlyProvider{}, llm.Request{}, nil)
			results <- err
		}()
	}
	a, c := <-results, <-results
	if !(a == nil && errors.Is(c, errCostLimit) || c == nil && errors.Is(a, errCostLimit)) || b.spent != 2 {
		t.Fatal(a, c, b.spent)
	}
}

func TestSubagentSlotsAreSharedAndReusable(t *testing.T) {
	parent := &TurnState{budget: newTurnBudget(0, 1)}
	child := &TurnState{budget: parent.budget}
	release, ok := parent.Budget().TrySubagent()
	if !ok {
		t.Fatal("first admission denied")
	}
	if _, ok := child.Budget().TrySubagent(); ok {
		t.Fatal("nested agent exceeded cap")
	}
	release()
	release, ok = parent.Budget().TrySubagent()
	if !ok {
		t.Fatal("slot not returned")
	}
	release()
}
