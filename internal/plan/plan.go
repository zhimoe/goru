package plan

import (
	"fmt"
	"slices"
	"strings"
	"sync"
)

const (
	StatusPending    = "pending"
	StatusInProgress = "in_progress"
	StatusCompleted  = "completed"
)

type Step struct {
	Step   string `json:"step"`
	Status string `json:"status"`
}

func ValidStatus(s string) bool {
	switch s {
	case StatusPending, StatusInProgress, StatusCompleted:
		return true
	default:
		return false
	}
}

// Board holds the current plan and notifies a listener on updates.
type Board struct {
	updateMu sync.Mutex
	mu       sync.Mutex
	steps    []Step
	emit     func([]Step)
}

func New() *Board { return &Board{} }

// The emitter may inspect Steps but must not call Update, which serializes notifications.
func (b *Board) SetEmitter(fn func([]Step)) {
	b.mu.Lock()
	b.emit = fn
	b.mu.Unlock()
}

func (b *Board) Update(steps []Step) ([]Step, error) {
	clean, err := Normalize(steps)
	if err != nil {
		return nil, err
	}
	b.updateMu.Lock()
	defer b.updateMu.Unlock()
	b.mu.Lock()
	b.steps = clean
	emit := b.emit
	b.mu.Unlock()
	if emit != nil {
		emit(slices.Clone(clean))
	}
	return slices.Clone(clean), nil
}

func Normalize(steps []Step) ([]Step, error) {
	if len(steps) == 0 {
		return nil, fmt.Errorf("plan must contain at least one step")
	}
	if len(steps) > 20 {
		return nil, fmt.Errorf("plan has too many steps (max 20)")
	}
	clean := make([]Step, 0, len(steps))
	for i, s := range steps {
		s.Step = strings.Trim(s.Step, " \t\n\r")
		if s.Step == "" {
			return nil, fmt.Errorf("plan step %d is empty", i+1)
		}
		if s.Status == "" {
			s.Status = StatusPending
		}
		if !ValidStatus(s.Status) {
			return nil, fmt.Errorf("plan step %d has invalid status %q", i+1, s.Status)
		}
		clean = append(clean, s)
	}
	return clean, nil
}

func (b *Board) Steps() []Step {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.steps)
}
