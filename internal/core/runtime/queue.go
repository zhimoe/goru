package runtime

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/store"
)

// QueueState is a consistent snapshot of a session's pending queue.
type QueueState struct {
	Revision int64                   `json:"revision"`
	Steering []protocol.QueuedPrompt `json:"steering"`
	FollowUp []protocol.QueuedPrompt `json:"followup"`
}

// QueuePatch updates editable fields of a queued item.
type QueuePatch struct {
	Text   *string
	Images *[]protocol.ImageAttachment
}

// QueueSteer enqueues a mid-turn steering instruction for sessionID.
func (r *Runtime) QueueSteer(ctx context.Context, sessionID, text string) (protocol.QueuedPrompt, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return protocol.QueuedPrompt{}, errors.New("instruction is required")
	}
	item, err := r.Engine.QueueSteerItem(ctx, sessionID, text)
	if err != nil {
		return protocol.QueuedPrompt{}, err
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}
	r.publishQueueUpdate(ctx, sessionID)
	return item, nil
}

// QueueFollowUp enqueues a prompt to execute automatically after the current turn finishes.
func (r *Runtime) QueueFollowUp(ctx context.Context, sessionID, text string, images []protocol.ImageAttachment) (protocol.QueuedPrompt, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return protocol.QueuedPrompt{}, errors.New("prompt text is required")
	}
	sess, err := r.Store.GetSession(ctx, sessionID)
	if err != nil {
		return protocol.QueuedPrompt{}, err
	}
	if !sameWorkspacePath(sess.Workspace, r.Config.Workspace) {
		return protocol.QueuedPrompt{}, store.ErrNotFound
	}
	fq, ok := r.Store.(store.FollowUpQueue)
	if !ok {
		return protocol.QueuedPrompt{}, errors.New("follow-up queue unavailable")
	}
	item := protocol.QueuedPrompt{
		ID:        uuid.New().String(),
		SessionID: sessionID,
		Kind:      "followup",
		Text:      text,
		Images:    images,
		CreatedAt: time.Now().UTC(),
	}
	if err := fq.EnqueueFollowUp(ctx, item); err != nil {
		return protocol.QueuedPrompt{}, err
	}
	r.publishQueueUpdate(ctx, sessionID)
	return item, nil
}

// QueueRevision returns the persisted queue revision for sessionID.
func (r *Runtime) QueueRevision(ctx context.Context, sessionID string) int64 {
	if qs, ok := r.Store.(store.QueueRevisionStore); ok {
		if rev, err := qs.QueueRevision(ctx, sessionID); err == nil {
			return rev
		}
	}
	return 0
}

// QueueState returns pending steering instructions, follow-up prompts and the
// session queue revision.
func (r *Runtime) QueueState(ctx context.Context, sessionID string) (QueueState, error) {
	steering, followUp, err := r.ListQueue(ctx, sessionID)
	if err != nil {
		return QueueState{}, err
	}
	return QueueState{Revision: r.QueueRevision(ctx, sessionID), Steering: steering, FollowUp: followUp}, nil
}

// ListQueue returns pending steering instructions and follow-up prompts for sessionID.
func (r *Runtime) ListQueue(ctx context.Context, sessionID string) (steering, followUp []protocol.QueuedPrompt, err error) {
	steering, err = r.Engine.PendingSteers(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	if steering == nil {
		steering = []protocol.QueuedPrompt{}
	}
	followUp = []protocol.QueuedPrompt{}
	if fq, ok := r.Store.(store.FollowUpQueue); ok {
		items, err := fq.ListFollowUps(ctx, sessionID)
		if err != nil {
			return nil, nil, err
		}
		if items != nil {
			followUp = items
		}
	}
	return steering, followUp, nil
}

// PopFollowUp removes and returns the oldest queued follow-up prompt for sessionID.
func (r *Runtime) PopFollowUp(ctx context.Context, sessionID string) (protocol.QueuedPrompt, bool, error) {
	fq, ok := r.Store.(store.FollowUpQueue)
	if !ok {
		return protocol.QueuedPrompt{}, false, nil
	}
	item, found, err := fq.PopFollowUp(ctx, sessionID)
	if err != nil || !found {
		return item, found, err
	}
	r.publishQueueUpdate(ctx, sessionID)
	return item, true, nil
}

// UpdateQueued edits a queued steer or follow-up item's text/images. When
// expectedRevision is non-zero it must match the current queue revision.
func (r *Runtime) UpdateQueued(ctx context.Context, sessionID, id string, patch QueuePatch, expectedRevision int64) (protocol.QueuedPrompt, error) {
	if expectedRevision != 0 {
		current := r.QueueRevision(ctx, sessionID)
		if current != expectedRevision {
			return protocol.QueuedPrompt{}, store.ErrQueueConflict
		}
	}
	steering, followUp, err := r.ListQueue(ctx, sessionID)
	if err != nil {
		return protocol.QueuedPrompt{}, err
	}
	for _, item := range steering {
		if item.ID != id {
			continue
		}
		if patch.Images != nil {
			return protocol.QueuedPrompt{}, errors.New("steer accepts a text prompt only")
		}
		text := item.Text
		if patch.Text != nil {
			text = strings.TrimSpace(*patch.Text)
		}
		if text == "" {
			return protocol.QueuedPrompt{}, errors.New("instruction is required")
		}
		uq, ok := r.Store.(interface {
			UpdateSteer(context.Context, string, string, string) (bool, error)
		})
		if !ok {
			return protocol.QueuedPrompt{}, errors.New("steer queue update unavailable")
		}
		updated, err := uq.UpdateSteer(ctx, sessionID, id, text)
		if err != nil {
			return protocol.QueuedPrompt{}, err
		}
		if !updated {
			return protocol.QueuedPrompt{}, store.ErrNotFound
		}
		item.Text = text
		r.publishQueueUpdate(ctx, sessionID)
		return item, nil
	}
	for _, item := range followUp {
		if item.ID != id {
			continue
		}
		fq, ok := r.Store.(store.FollowUpQueue)
		if !ok {
			return protocol.QueuedPrompt{}, errors.New("follow-up queue unavailable")
		}
		text := item.Text
		if patch.Text != nil {
			text = strings.TrimSpace(*patch.Text)
		}
		images := item.Images
		if patch.Images != nil {
			images = *patch.Images
		}
		if text == "" && len(images) == 0 {
			return protocol.QueuedPrompt{}, errors.New("prompt text is required")
		}
		updated, err := fq.UpdateFollowUp(ctx, sessionID, id, text, images)
		if err != nil {
			return protocol.QueuedPrompt{}, err
		}
		if !updated {
			return protocol.QueuedPrompt{}, store.ErrNotFound
		}
		item.Text = text
		item.Images = images
		r.publishQueueUpdate(ctx, sessionID)
		return item, nil
	}
	return protocol.QueuedPrompt{}, store.ErrNotFound
}

// RemoveQueued deletes one queued steer or follow-up item by ID.
func (r *Runtime) RemoveQueued(ctx context.Context, sessionID, id string) (bool, error) {
	if removed, err := r.Engine.RemoveSteer(ctx, sessionID, id); err != nil || removed {
		if removed {
			r.publishQueueUpdate(ctx, sessionID)
		}
		return removed, err
	}
	if fq, ok := r.Store.(store.FollowUpQueue); ok {
		removed, err := fq.RemoveFollowUp(ctx, sessionID, id)
		if removed {
			r.publishQueueUpdate(ctx, sessionID)
		}
		return removed, err
	}
	return false, nil
}

// ClearQueue clears all pending steers and follow-ups for sessionID.
func (r *Runtime) ClearQueue(ctx context.Context, sessionID string) error {
	if err := r.Engine.ClearSteers(ctx, sessionID); err != nil {
		return err
	}
	if fq, ok := r.Store.(store.FollowUpQueue); ok {
		if err := fq.ClearFollowUps(ctx, sessionID); err != nil {
			return err
		}
	}
	r.publishQueueUpdate(ctx, sessionID)
	return nil
}

// QueueUpdatePayload builds the standardized payload for EventQueueUpdate.
func (r *Runtime) QueueUpdatePayload(ctx context.Context, sessionID string) map[string]any {
	state, err := r.QueueState(ctx, sessionID)
	if err != nil {
		return map[string]any{"revision": int64(0), "steering": []protocol.QueuedPrompt{}, "followup": []protocol.QueuedPrompt{}}
	}
	return map[string]any{"revision": state.Revision, "steering": state.Steering, "followup": state.FollowUp}
}
