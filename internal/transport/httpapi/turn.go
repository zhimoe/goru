package httpapi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
)

func (s *Server) startTurn(ctx context.Context, job store.Job, wait bool) (protocol.TurnTrace, int, error) {
	sid, prompt := job.Run.SessionID, job.Prompt
	recovering := job.Run.TurnID != ""
	if sid == "" || strings.TrimSpace(sid) != sid {
		return protocol.TurnTrace{}, http.StatusBadRequest, fmt.Errorf("invalid session ID")
	}
	if strings.TrimSpace(prompt) == "" {
		return protocol.TurnTrace{}, http.StatusBadRequest, fmt.Errorf("prompt is required")
	}
	broker := s.brokerFor(sid)
	broker.Lock()
	if broker.ClosedLocked() {
		broker.Unlock()
		return protocol.TurnTrace{}, 409, fmt.Errorf("session closed")
	}
	if job.Key != "" && !recovering {
		job.Digest = jobRequestDigest(prompt, job.Schema, job.Images)
		job.Key = digest(job.Key)
		s.keyMu.Lock()
		prev := s.keys[sid][job.Key]
		s.keyMu.Unlock()
		if s.jobs != nil {
			turn, hash, err := s.jobs.LookupKey(ctx, sid, job.Key)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				broker.Unlock()
				return protocol.TurnTrace{}, 500, err
			}
			prev = requestKey{turn, hash}
		}
		if prev.turn != "" {
			broker.Unlock()
			if prev.digest != job.Digest {
				return protocol.TurnTrace{}, 409, fmt.Errorf("key reused with different request")
			}
			if wait {
				traces, err := s.rt.Store.ListTraces(ctx, sid, 0)
				if err != nil {
					return protocol.TurnTrace{}, 500, err
				}
				for _, tr := range traces {
					if tr.TurnID == prev.turn {
						return tr, 200, nil
					}
				}
			}
			return protocol.TurnTrace{SessionID: sid, TurnID: prev.turn}, 202, nil
		}
	}
	if broker.ActiveTurnLocked() != "" {
		broker.Unlock()
		return protocol.TurnTrace{}, http.StatusConflict, fmt.Errorf("session %s is currently running a turn", sid)
	}
	s.turnsMu.Lock()
	if s.lifetime.Err() != nil {
		s.turnsMu.Unlock()
		broker.Unlock()
		return protocol.TurnTrace{}, http.StatusServiceUnavailable, fmt.Errorf("server is shutting down")
	}
	s.turns.Add(1)
	s.turnsMu.Unlock()
	turnID := cmp.Or(job.Run.TurnID, uuid.New().String())
	parent := ctx
	if !wait {
		parent = context.Background()
	}
	runCtx, cancel := context.WithCancel(parent)
	stopOnShutdown := context.AfterFunc(s.lifetime, cancel)
	release := func() {
		stopOnShutdown()
		cancel()
		s.turns.Done()
	}
	broker.SetTurnLocked(turnID, cancel)
	runRecord := protocol.TurnRun{TurnID: turnID, SessionID: sid, Status: protocol.TurnRunRunning, CreatedAt: time.Now().UTC()}
	title := []rune(prompt)
	_, persistErr := s.rt.Engine.EnsureSession(ctx, sid, string(title[:min(len(title), 60)]), "", "")
	if recovering {
		runRecord = job.Run
	} else if persistErr == nil {
		job.Run = runRecord
		job.Mode = s.rt.Policy.SessionMode(sid)
		job.Provider, job.Model = s.rt.Engine.SessionModel(sid)
		if s.jobs != nil {
			persistErr = s.jobs.Enqueue(ctx, job)
		} else {
			persistErr = s.rt.Store.SaveTurnRun(ctx, runRecord)
			if persistErr == nil && job.Key != "" {
				s.keyMu.Lock()
				if s.keys[sid] == nil {
					s.keys[sid] = map[string]requestKey{}
				}
				s.keys[sid][job.Key] = requestKey{turnID, job.Digest}
				s.keyMu.Unlock()
			}
		}
	}
	if err := persistErr; err != nil {
		defer release()
		broker.ClearTurnLocked()
		broker.Unlock()
		if errors.Is(err, store.ErrJobBusy) {
			return protocol.TurnTrace{}, 409, err
		}
		msg, _ := s.rt.Redactor.RedactString(err.Error())
		slog.Error("persist accepted run", "session_id", sid, "turn_id", turnID, "error", msg)
		return protocol.TurnTrace{}, http.StatusInternalServerError, fmt.Errorf("could not persist the run")
	}

	broker.Unlock()
	approvalHook := protocol.ApprovalHookFunc(func(aCtx context.Context, req protocol.ApprovalRequest) (decision protocol.ApprovalDecision, err error) {
		ch := make(chan protocol.ApprovalDecision)
		s.approvalsMu.Lock()
		s.approvals[req.ID] = pendingReply[protocol.ApprovalDecision]{sid, ch, aCtx.Done()}
		s.approvalsMu.Unlock()
		broker.publishPending(req.ID, protocol.Event{
			SessionID: sid,
			TurnID:    req.TurnID,
			Type:      protocol.EventApprovalRequired,
			Payload: s.rt.Redactor.RedactMap(map[string]any{
				"approval_id": req.ID, "tool_name": req.ToolName, "risk_level": req.RiskLevel,
				"summary": req.Summary, "diff": req.Diff, "args": req.Args,
			}),
		})
		defer func() {
			s.approvalsMu.Lock()
			delete(s.approvals, req.ID)
			s.approvalsMu.Unlock()
			broker.resolvePending(req.ID, protocol.Event{
				SessionID: sid, TurnID: req.TurnID, Type: protocol.EventApprovalResolved,
				Payload: map[string]any{"approval_id": req.ID, "approved": err == nil && decision.Approved, "always": decision.AlwaysAllow},
			})
		}()
		select {
		case <-aCtx.Done():
			return protocol.ApprovalDecision{Approved: false, Reason: "timeout/cancelled"}, aCtx.Err()
		case dec := <-ch:
			return dec, nil
		}
	})

	askHook := protocol.AskHookFunc(func(aCtx context.Context, req protocol.AskRequest) (protocol.AskResponse, error) {
		ch := make(chan protocol.AskResponse)
		s.asksMu.Lock()
		s.asks[req.ID] = pendingReply[protocol.AskResponse]{sid, ch, aCtx.Done()}
		s.asksMu.Unlock()
		defer func() {
			s.asksMu.Lock()
			delete(s.asks, req.ID)
			s.asksMu.Unlock()
			broker.resolvePending(req.ID, protocol.Event{
				SessionID: sid, TurnID: turnID, Type: protocol.EventAskResolved, Payload: map[string]any{"ask_id": req.ID},
			})
		}()
		broker.publishPending(req.ID, protocol.Event{
			SessionID: sid,
			TurnID:    turnID, Type: protocol.EventAskRequired,
			Payload: s.rt.Redactor.RedactMap(map[string]any{
				"ask_id":      req.ID,
				"question":    req.Question,
				"options":     req.Options,
				"multiple":    req.Multiple,
				"allow_other": req.AllowOther,
				"questions":   req.Questions,
			}),
		})
		select {
		case <-aCtx.Done():
			return protocol.AskResponse{Cancelled: true}, aCtx.Err()
		case ans := <-ch:
			return ans, nil
		}
	})

	execute := func(owner string) (protocol.TurnTrace, error) {
		var done protocol.Event
		trace, err := s.rt.RunTurn(runCtx, engine.TurnInput{
			SessionID:    sid,
			TurnID:       turnID,
			OutputSchema: job.Schema, Prompt: prompt, Images: job.Images, Model: job.Model, ExpectedProvider: job.Provider, ApprovalMode: job.Mode,
			ApprovalHook: approvalHook,
			AskHook:      askHook,
		}, func(ev protocol.Event) {
			// Publish interaction events from the hooks after their reply channels exist.
			switch ev.Type {
			case protocol.EventApprovalRequired, protocol.EventApprovalResolved:
			case protocol.EventDone:
				done = ev
			default:
				broker.publish(ev)
			}
		})
		if done.Type == "" {
			done = protocol.Event{
				SessionID: sid, TurnID: turnID, Type: protocol.EventDone,
				Payload: map[string]any{"stop_reason": "error", "trace_persisted": false},
			}
			if runCtx.Err() != nil {
				done.Payload["stop_reason"] = "cancelled"
			}
			if err != nil {
				msg, _ := s.rt.Redactor.RedactString(err.Error())
				done.Payload["error"] = msg
			}
		}
		runRecord.Status = protocol.TurnRunFinished
		reason, _ := done.Payload["stop_reason"].(string)
		runRecord.StopReason = protocol.StopReason(reason)
		runRecord.FinishedAt = time.Now().UTC()
		saveCtx, stop := context.WithTimeout(context.WithoutCancel(runCtx), 5*time.Second)
		var saveErr error
		if s.jobs != nil {
			saveErr = s.jobs.FinishJob(saveCtx, runRecord, owner)
		} else {
			saveErr = s.rt.Store.SaveTurnRun(saveCtx, runRecord)
		}
		stop()
		done.Payload["run_persisted"] = saveErr == nil
		if saveErr != nil {
			msg, _ := s.rt.Redactor.RedactString(saveErr.Error())
			slog.Error("persist terminal run", "session_id", sid, "turn_id", turnID, "error", msg)
			if err == nil {
				err = fmt.Errorf("could not persist the terminal run")
			}
		}
		broker.Lock()
		broker.ClearTurnLocked()
		broker.PublishLocked(done)
		broker.Unlock()
		if err == nil && runCtx.Err() == nil && s.lifetime.Err() == nil {
			if next, ok, popErr := s.rt.PopFollowUp(s.lifetime, sid); popErr == nil && ok {
				broker.publish(protocol.Event{
					SessionID: sid,
					Type:      protocol.EventQueueUpdate,
					Payload:   s.rt.QueueUpdatePayload(s.lifetime, sid),
				})
				go func() {
					_, _, _ = s.startTurn(s.lifetime, store.Job{
						Run:    protocol.TurnRun{SessionID: sid},
						Prompt: next.Text,
						Images: next.Images,
					}, false)
				}()
			}
		}
		return trace, err
	}

	run := func() (protocol.TurnTrace, error) {
		defer release()
		select {
		case s.workers <- struct{}{}:
			defer func() { <-s.workers }()
		case <-runCtx.Done():
		}
		trace, err := s.worker(runCtx, job, cancel, execute)
		if err != nil {
			broker.Lock()
			if broker.ActiveTurnLocked() == turnID {
				broker.ClearTurnLocked()
			}
			broker.Unlock()
		}
		return trace, err
	}
	if wait {
		trace, err := run()
		if err != nil {
			return trace, http.StatusInternalServerError, err
		}
		return trace, http.StatusOK, nil
	}

	go func() {
		_, _ = run()
	}()
	return protocol.TurnTrace{SessionID: sid, TurnID: turnID}, http.StatusAccepted, nil
}

func jobRequestDigest(prompt, schema string, images []protocol.ImageAttachment) string {
	return digest(protocol.MarshalJSONString(struct {
		Prompt string                     `json:"prompt"`
		Schema string                     `json:"schema"`
		Images []protocol.ImageAttachment `json:"images"`
	}{Prompt: prompt, Schema: schema, Images: images}))
}
