package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zhimoe/mote/internal/core/engine"
	"github.com/zhimoe/mote/internal/llm"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/store"
)

type submitStubProvider struct{}

func (*submitStubProvider) Name() string { return "stub" }
func (*submitStubProvider) Stream(context.Context, llm.Request, func(llm.Delta)) (llm.Response, error) {
	return llm.Response{Text: "ok", StopReason: "end_turn"}, nil
}

func newSubmitRuntime(t *testing.T, inMemory bool) *Runtime {
	t.Helper()
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	rt, err := New(t.Context(), Options{
		Workspace:      t.TempDir(),
		InMemoryStore:  inMemory,
		DisableMCP:     true,
		ApprovalMode:   "auto",
		CustomProvider: &submitStubProvider{},
	})
	if err != nil {
		t.Fatalf("runtime.New: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	return rt
}

func TestSubmitInputMatrix(t *testing.T) {
	rt := newSubmitRuntime(t, true)
	sess, err := rt.NewSession(t.Context(), "submit")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	decision, err := rt.SubmitInput(ctx, SubmitInput{SessionID: sess.ID, Text: "first", Mode: SubmitStartOrReject})
	if err != nil || decision.Outcome != "started" || decision.TurnID == "" {
		t.Fatalf("idle start: %+v %v", decision, err)
	}
	firstTurn := decision.TurnID

	// While running, each policy produces its documented outcome.
	decision, err = rt.SubmitInput(ctx, SubmitInput{SessionID: sess.ID, Text: "blocked", Mode: SubmitStartOrReject})
	if !errors.Is(err, engine.ErrSessionBusy) || decision.Outcome != "rejected" {
		t.Fatalf("busy reject: %+v %v", decision, err)
	}
	decision, err = rt.SubmitInput(ctx, SubmitInput{SessionID: sess.ID, Text: "steer me", Mode: SubmitStartOrSteer})
	if err != nil || decision.Outcome != "steered" || decision.QueueID == "" || decision.TurnID != firstTurn {
		t.Fatalf("busy steer: %+v %v", decision, err)
	}
	decision, err = rt.SubmitInput(ctx, SubmitInput{SessionID: sess.ID, Text: "queue me", Mode: SubmitStartOrQueue})
	if err != nil || decision.Outcome != "queued" || decision.QueueID == "" {
		t.Fatalf("busy queue: %+v %v", decision, err)
	}
	// Stale expected turn IDs are rejected.
	decision, err = rt.SubmitInput(ctx, SubmitInput{SessionID: sess.ID, Text: "old", Mode: SubmitStartOrSteer, ExpectedTurnID: "another"})
	if !errors.Is(err, ErrStaleTurn) || decision.Outcome != "rejected" {
		t.Fatalf("stale steer: %+v %v", decision, err)
	}
	// Steer only accepts text.
	if _, err := rt.SubmitInput(ctx, SubmitInput{SessionID: sess.ID, Text: "with image", Images: []protocol.ImageAttachment{{MIMEType: "image/png", Data: "AA=="}}, Mode: SubmitStartOrSteer}); err == nil {
		t.Fatal("steer accepted images")
	}

	state, err := rt.QueueState(ctx, sess.ID)
	if err != nil || state.Revision == 0 || len(state.Steering) != 1 || len(state.FollowUp) != 1 {
		t.Fatalf("queue state: %+v %v", state, err)
	}
	if state.Steering[0].CreatedAt.IsZero() || state.FollowUp[0].CreatedAt.IsZero() {
		t.Fatalf("queue missing created_at: %+v", state)
	}

	// Cancelling rejects steer but still accepts queued follow-ups.
	cancelled, err := rt.CancelTurn(ctx, sess.ID, firstTurn)
	if err != nil || !cancelled {
		t.Fatalf("cancel: %v %v", cancelled, err)
	}
	decision, err = rt.SubmitInput(ctx, SubmitInput{SessionID: sess.ID, Text: "late steer", Mode: SubmitStartOrSteer})
	if !errors.Is(err, ErrTurnCancelling) || decision.Outcome != "rejected" {
		t.Fatalf("steer while cancelling: %+v %v", decision, err)
	}
	decision, err = rt.SubmitInput(ctx, SubmitInput{SessionID: sess.ID, Text: "after cancel", Mode: SubmitStartOrQueue})
	if err != nil || decision.Outcome != "queued" {
		t.Fatalf("queue while cancelling: %+v %v", decision, err)
	}
	rt.FinishTurn(sess.ID, firstTurn)

	// Idle after release starts a new turn.
	decision, err = rt.SubmitInput(ctx, SubmitInput{SessionID: sess.ID, Text: "second", Mode: SubmitStartOrReject})
	if err != nil || decision.Outcome != "started" || decision.TurnID == firstTurn {
		t.Fatalf("second start: %+v %v", decision, err)
	}
	rt.FinishTurn(sess.ID, decision.TurnID)
}

func TestSubmitInputIdempotency(t *testing.T) {
	rt := newSubmitRuntime(t, true)
	sess, err := rt.NewSession(t.Context(), "idem")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	in := SubmitInput{SessionID: sess.ID, Text: "once", Mode: SubmitStartOrReject, IdempotencyKey: "k1"}
	first, err := rt.SubmitInput(ctx, in)
	if err != nil || first.Outcome != "started" {
		t.Fatalf("first: %+v %v", first, err)
	}
	second, err := rt.SubmitInput(ctx, in)
	if err != nil || second.TurnID != first.TurnID || second.Reason != "duplicate" {
		t.Fatalf("duplicate: %+v %v", second, err)
	}
	in.Text = "different"
	if _, err := rt.SubmitInput(ctx, in); !errors.Is(err, ErrSubmitConflict) {
		t.Fatalf("conflict: %v", err)
	}
	rt.FinishTurn(sess.ID, first.TurnID)
}

func TestQueueUpdateRevisionAndPersistence(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	ws := t.TempDir()
	open := func() *Runtime {
		t.Helper()
		rt, err := New(t.Context(), Options{Workspace: ws, DisableMCP: true, ApprovalMode: "auto", CustomProvider: &submitStubProvider{}})
		if err != nil {
			t.Fatalf("runtime.New: %v", err)
		}
		return rt
	}
	rt := open()
	sess, err := rt.NewSession(t.Context(), "queue")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	steer, err := rt.QueueSteer(ctx, sess.ID, "first steer")
	if err != nil {
		t.Fatal(err)
	}
	follow, err := rt.QueueFollowUp(ctx, sess.ID, "first follow", nil)
	if err != nil {
		t.Fatal(err)
	}
	state, _ := rt.QueueState(ctx, sess.ID)
	rev := state.Revision
	if rev != 2 {
		t.Fatalf("revision after two enqueues = %d", rev)
	}
	// Stale revision conflicts without mutating.
	if _, err := rt.UpdateQueued(ctx, sess.ID, follow.ID, QueuePatch{Text: stringPtr("changed")}, rev-1); !errors.Is(err, store.ErrQueueConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	updated, err := rt.UpdateQueued(ctx, sess.ID, follow.ID, QueuePatch{Text: stringPtr("edited follow")}, rev)
	if err != nil || updated.Text != "edited follow" {
		t.Fatalf("update follow: %+v %v", updated, err)
	}
	if _, err := rt.UpdateQueued(ctx, sess.ID, steer.ID, QueuePatch{Text: stringPtr("edited steer")}, 0); err != nil {
		t.Fatalf("update steer: %v", err)
	}
	// Images are not accepted for steer edits.
	imgs := []protocol.ImageAttachment{{MIMEType: "image/png", Data: "AA=="}}
	if _, err := rt.UpdateQueued(ctx, sess.ID, steer.ID, QueuePatch{Images: &imgs}, 0); err == nil {
		t.Fatal("steer image edit allowed")
	}
	state, _ = rt.QueueState(ctx, sess.ID)
	if state.Revision <= rev || state.FollowUp[0].Text != "edited follow" || state.Steering[0].Text != "edited steer" {
		t.Fatalf("updated state: %+v", state)
	}
	rev = state.Revision
	rt.FinishTurn(sess.ID, "unused")
	_ = rt.Close()

	// Restart against the same SQLite workspace: texts and revision survive.
	rt2 := open()
	defer rt2.Close()
	state2, err := rt2.QueueState(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state2.Revision != rev || len(state2.FollowUp) != 1 || state2.FollowUp[0].Text != "edited follow" || len(state2.Steering) != 1 || state2.Steering[0].Text != "edited steer" {
		t.Fatalf("restarted state: %+v want rev %d", state2, rev)
	}
	if _, err := rt2.RemoveQueued(ctx, sess.ID, steer.ID); err != nil {
		t.Fatal(err)
	}
	if removed, err := rt2.RemoveQueued(ctx, sess.ID, follow.ID); err != nil || !removed {
		t.Fatalf("remove follow: %v %v", removed, err)
	}
	state3, _ := rt2.QueueState(ctx, sess.ID)
	if len(state3.Steering) != 0 || len(state3.FollowUp) != 0 || state3.Revision <= rev {
		t.Fatalf("after remove: %+v", state3)
	}
	// Clear increments revision and empties the queue.
	if _, err := rt2.QueueFollowUp(ctx, sess.ID, "again", nil); err != nil {
		t.Fatal(err)
	}
	beforeClear, _ := rt2.QueueState(ctx, sess.ID)
	if err := rt2.ClearQueue(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	afterClear, _ := rt2.QueueState(ctx, sess.ID)
	if len(afterClear.FollowUp) != 0 || afterClear.Revision <= beforeClear.Revision {
		t.Fatalf("after clear: %+v", afterClear)
	}
}

func stringPtr(s string) *string { return &s }

func TestQueueUpdateMemoryStore(t *testing.T) {
	rt := newSubmitRuntime(t, true)
	sess, err := rt.NewSession(t.Context(), "mem")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	item, err := rt.QueueFollowUp(ctx, sess.ID, "before", nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	_ = deadline
	updated, err := rt.UpdateQueued(ctx, sess.ID, item.ID, QueuePatch{Text: stringPtr("after")}, 0)
	if err != nil || updated.Text != "after" {
		t.Fatalf("memory update: %+v %v", updated, err)
	}
	if state, _ := rt.QueueState(ctx, sess.ID); len(state.FollowUp) != 1 || state.FollowUp[0].Text != "after" || state.Revision != 2 {
		t.Fatalf("memory state: %+v", state)
	}
}
