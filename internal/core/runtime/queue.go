package runtime

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/store"
)

// QueueSteer enqueues a mid-turn steering instruction for sessionID.
func (r *Runtime) QueueSteer(ctx context.Context, sessionID, text string) (protocol.QueuedPrompt, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return protocol.QueuedPrompt{}, errors.New("instruction is required")
	}
	return r.Engine.QueueSteerItem(ctx, sessionID, text)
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
	}
	if err := fq.EnqueueFollowUp(ctx, item); err != nil {
		return protocol.QueuedPrompt{}, err
	}
	return item, nil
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
	return fq.PopFollowUp(ctx, sessionID)
}

// RemoveQueued deletes one queued steer or follow-up item by ID.
func (r *Runtime) RemoveQueued(ctx context.Context, sessionID, id string) (bool, error) {
	if removed, err := r.Engine.RemoveSteer(ctx, sessionID, id); err != nil || removed {
		return removed, err
	}
	if fq, ok := r.Store.(store.FollowUpQueue); ok {
		return fq.RemoveFollowUp(ctx, sessionID, id)
	}
	return false, nil
}

// ClearQueue clears all pending steers and follow-ups for sessionID.
func (r *Runtime) ClearQueue(ctx context.Context, sessionID string) error {
	if err := r.Engine.ClearSteers(ctx, sessionID); err != nil {
		return err
	}
	if fq, ok := r.Store.(store.FollowUpQueue); ok {
		return fq.ClearFollowUps(ctx, sessionID)
	}
	return nil
}

// QueueUpdatePayload builds the standardized payload for EventQueueUpdate.
func (r *Runtime) QueueUpdatePayload(ctx context.Context, sessionID string) map[string]any {
	steering, followUp, err := r.ListQueue(ctx, sessionID)
	if err != nil {
		return map[string]any{"steering": []protocol.QueuedPrompt{}, "followup": []protocol.QueuedPrompt{}}
	}
	return map[string]any{"steering": steering, "followup": followUp}
}
