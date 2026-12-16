package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"uuid"

	"github.com/zhimoe/mote/internal/config"
	"github.com/zhimoe/mote/internal/llm"

	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/store"
	"github.com/zhimoe/mote/internal/tools"
)

// deriveSessionTitle condenses the first prompt into a short single-line title.
func deriveSessionTitle(prompt string) string {
	flat := strings.Join(strings.Fields(prompt), " ")
	if flat == "" {
		return ""
	}
	const maxRunes = 60
	runes := []rune(flat)
	if len(runes) <= maxRunes {
		return flat
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

// isGenericSessionTitle reports whether title is a placeholder assigned before
// any user prompt was available.
func isGenericSessionTitle(title string) bool {
	switch strings.ToLower(strings.TrimSpace(title)) {
	case "", "cli session", "new session", "new chat", "untitled", "(untitled)":
		return true
	}
	return false
}

// RunTurn executes a full streaming agent turn (LLM calls + tool execution + compaction + tracing).
func (e *Engine) RunTurn(ctx context.Context, in TurnInput, emit func(protocol.Event)) (protocol.TurnTrace, error) {
	e.mu.RLock()
	choice := ModelChoice{Provider: e.provider, Name: e.providerName, Model: e.model}
	if c, ok := e.sessions[in.SessionID]; ok {
		choice = c
	}
	if parent := CurrentTurn(ctx); parent != nil {
		choice = parent.ModelChoice
	}
	choice.Model = cmp.Or(in.Model, choice.Model)
	prof, hasProfile := e.cfg.Profiles[choice.Name]
	if hasProfile && choice.ThinkingLevel != "" {
		kind := prof.Provider
		if kind == "" {
			kind = config.ProviderType(choice.Name)
		}
		prof.ReasoningEffort = config.ClampThinkingLevel(kind, choice.Model, choice.ThinkingLevel)
	}
	prov, provName, model := choice.Provider, choice.Name, choice.Model
	sysPrompt := e.systemPrompt
	e.mu.RUnlock()

	if in.ExpectedProvider != "" && provName != in.ExpectedProvider {
		return protocol.TurnTrace{}, fmt.Errorf("queued provider is no longer active")
	}
	if prov == nil {
		if choice.Name != "" {
			return protocol.TurnTrace{}, fmt.Errorf("no API key configured for provider %q (run `mote login`)", choice.Name)
		}
		return protocol.TurnTrace{}, fmt.Errorf("no LLM provider configured (run `mote login` or set API key)")
	}

	// Atomically claim the session before reading branch state or appending messages.
	schema, err := ResolveSchema(in.OutputSchema)
	if err != nil {
		return protocol.TurnTrace{}, err
	}
	sessID := strings.TrimSpace(in.SessionID)
	if sessID == "" {
		sessID = uuid.New().String()
	}
	if in.Registry != nil {
		ctx = context.WithValue(ctx, registryKey{}, in.Registry)
	}
	if in.ToolWorkspace != "" {
		sysPrompt = strings.ReplaceAll(sysPrompt, e.cfg.Workspace, in.ToolWorkspace)
	}
	timeoutSec := cmp.Or(e.cfg.Agent.TurnTimeoutSec, 600)
	turnCtx, cancel := context.WithTimeout(tools.WithScope(ctx, sessID, in.AllowedTools), time.Duration(timeoutSec)*time.Second)

	e.activeMu.Lock()
	if _, busy := e.cancels[sessID]; busy {
		e.activeMu.Unlock()
		cancel()
		return protocol.TurnTrace{SessionID: sessID}, fmt.Errorf("%w: %s", ErrSessionBusy, sessID)
	}
	e.cancels[sessID] = cancel
	e.activeMu.Unlock()
	defer func() {
		cancel()
		e.activeMu.Lock()
		delete(e.cancels, sessID)
		e.activeMu.Unlock()
	}()

	title := deriveSessionTitle(in.Prompt)
	turnID := in.TurnID
	if turnID == "" {
		turnID = uuid.New().String()
	}
	started := time.Now().UTC()
	trace := protocol.TurnTrace{
		TurnID:    turnID,
		SessionID: sessID,
		Provider:  provName,
		Model:     model,
		UserInput: in.Prompt,
		StartedAt: started,
	}

	sess, err := e.EnsureSession(turnCtx, sessID, title, "", "")
	if err != nil {
		// Delegation publishes a child session before starting the turn. A stop
		// can race the initial SQLite read, before event handlers are attached.
		if in.Depth > 0 && turnCtx.Err() != nil {
			return e.finishTurn(turnCtx, trace, nil, err)
		}
		return protocol.TurnTrace{SessionID: sessID}, err
	}
	// Sessions created before their first prompt (by the TUI, desktop host, or
	// SDK) start with a generic title. Derive a readable one from the first
	// user message instead of waiting for an external title request.
	if isGenericSessionTitle(sess.Title) && strings.TrimSpace(sess.HeadEventID) == "" && title != "" && title != sess.Title {
		sess.Title = title
		sess.UpdatedAt = time.Now().UTC()
		_ = e.store.UpdateSession(turnCtx, sess)
	}
	send := func(evType protocol.EventType, payload map[string]any) {
		if emit == nil {
			return
		}
		if e.redactor != nil {
			payload = e.redactor.RedactMap(payload)
		}
		emit(protocol.Event{
			Seq:       e.seq.Add(1),
			ID:        uuid.New().String(),
			SessionID: sess.ID,
			TurnID:    turnID,
			Timestamp: time.Now().UTC(),
			Type:      evType,
			Payload:   payload,
		})
	}

	state := &TurnState{ID: turnID, ModelChoice: choice, Send: send, usage: &trace.Usage, Mode: e.policy.SessionMode(sessID)}
	if in.ApprovalMode != "" {
		mode, err := config.ParsePermissionMode(in.ApprovalMode)
		if err != nil {
			return protocol.TurnTrace{SessionID: sess.ID}, err
		}
		in.ApprovalMode = mode
	}
	if !config.IsReadOnlyMode(state.Mode) && in.ApprovalMode != "" {
		state.Mode = in.ApprovalMode
	}
	if parent := CurrentTurn(ctx); parent != nil {
		state.Mode = parent.Mode
		state.budget = parent.budget
	} else if shared, ok := ctx.Value(budgetKey{}).(*TurnBudget); ok {
		state.budget = shared
	} else {
		state.budget = newTurnBudget(e.cfg.Agent.MaxCostUSD, cmp.Or(e.cfg.Agent.MaxParallelAgents, 4))
	}
	turnCtx = context.WithValue(turnCtx, stateKey{}, state)
	if state.Mode == "plan" || in.AskHook != nil {
		e.turnRegistry(turnCtx).Activate(turnCtx, "update_plan")
	}
	if in.AskHook != nil {
		e.turnRegistry(turnCtx).Activate(turnCtx, "ask_question")
	}
	send(protocol.EventTurnStart, map[string]any{
		"provider": provName,
		"model":    model,
	})

	if e.plugins != nil {
		if blocked, reason := e.plugins.RunHooks(turnCtx, "user_prompt", map[string]any{
			"session_id": sess.ID,
			"prompt":     in.Prompt,
		}); blocked {
			err := fmt.Errorf("prompt blocked by plugin: %s", reason)
			return e.finishTurn(turnCtx, trace, send, err)
		}
	}

	// Append user message to session tree.
	userMsg := protocol.Message{
		ID:        uuid.New().String(),
		ParentID:  sess.HeadEventID,
		SessionID: sess.ID,
		Role:      protocol.RoleUser,
		Content:   in.Prompt,
		Images:    in.Images,
		Metadata:  in.Metadata,
		CreatedAt: time.Now().UTC(),
	}
	if err := e.store.AppendMessage(turnCtx, userMsg); err != nil {
		return e.finishTurn(turnCtx, trace, send, err)
	}
	headID := userMsg.ID

	if in.SystemExtra != "" {
		sysPrompt = sysPrompt + "\n\n" + in.SystemExtra
	}
	if block := runtimePromptBlock(state.Mode, e.cfg.Sandbox.Mode, in.ReadOnly); block != "" {
		sysPrompt = sysPrompt + "\n\n" + block
	}

	if schema != nil {
		sysPrompt += "\nReturn only valid JSON matching this schema in the final answer:\n" + in.OutputSchema
	}
	validOutput := schema == nil
	var correction []protocol.Message
	var toolCorrection []protocol.Message
	invalidToolRetries := 0
	maxTurns := cmp.Or(in.MaxTurns, e.cfg.Agent.MaxTurns, 50)
	var recent [][32]byte
	var previousInput int

	retriedOverflow := false
	for step := 1; step <= maxTurns; step++ {
		trace.Steps = step
		if turnCtx.Err() != nil {
			trace.StopReason = "cancelled"
			trace.Error = turnCtx.Err().Error()
			break
		}

		// Inject any queued mid-turn steer messages.
		var pending []protocol.Message
		if q, ok := e.store.(store.SteerQueue); ok {
			pending, err = q.PendingSteers(turnCtx, sess.ID)
			if err != nil {
				return e.finishTurn(turnCtx, trace, send, err)
			}
		} else {
			for _, item := range e.drainSteer(sess.ID) {
				pending = append(pending, protocol.Message{ID: item.ID, Content: item.Text})
			}
		}
		for _, item := range pending {
			steerText := item.Content
			sm := protocol.Message{ID: item.ID,
				ParentID:  headID,
				SessionID: sess.ID,
				Role:      protocol.RoleUser,
				Content:   "[User Steer] " + steerText,
				Kind:      "steer",
				CreatedAt: time.Now().UTC(),
			}
			if err := e.store.AppendMessage(turnCtx, sm); err != nil {
				return e.finishTurn(turnCtx, trace, send, err)
			}
			headID = sm.ID
			send(protocol.EventSteerInjected, protocol.TextPayload(steerText))
		}

		history, err := e.buildContextMessages(turnCtx, sess.ID, headID)
		if err != nil {
			return e.finishTurn(turnCtx, trace, send, err)
		}

		// Auto-compaction if estimated tokens exceed threshold.
		specs := e.turnRegistry(turnCtx).SpecsFor(turnCtx)
		estimate := estimateTokens(history) + (len(sysPrompt)+len(protocol.MarshalJSONString(specs)))/4
		if e.cfg.Agent.CompactThreshold > 0 && max(estimate, previousInput) > e.cfg.Agent.CompactThreshold {
			newHead, err := e.compact(turnCtx, sess.ID, send)
			if err != nil {
				return e.finishTurn(turnCtx, trace, send, err)
			}
			if newHead != "" && newHead != headID {
				headID = newHead
				history, err = e.buildContextMessages(turnCtx, sess.ID, headID)
				if err != nil {
					return e.finishTurn(turnCtx, trace, send, err)
				}
			}
		}

		if state.Exhausted() {
			trace.StopReason = "cost_limit"
			break
		}
		msgs := history
		if len(correction) > 0 {
			msgs = append(msgs, correction...)
		} else if len(toolCorrection) > 0 {
			msgs = append(msgs, toolCorrection...)
		}
		req := llm.Request{
			OutputSchema: in.OutputSchema,
			Model:        model,
			System:       sysPrompt,
			Messages:     msgs,
			Tools:        specs,
		}
		if correction != nil {
			req.Tools = nil
		}
		if hasProfile {
			req.MaxTokens = prof.MaxTokens
			req.Temperature = prof.Temperature
			req.ReasoningEffort = prof.ReasoningEffort
			req.ThinkingBudget = prof.ThinkingBudget
		}

		text, thinking := e.redactor.Stream(), e.redactor.Stream()
		emitText := func(kind protocol.EventType, chunk string) {
			if chunk != "" {
				send(kind, protocol.TextPayload(chunk))
			}
		}
		requestStart := time.Now()
		resp, err := state.budget.stream(turnCtx, prov, req, func(d llm.Delta) {
			emitText(protocol.EventThinkingDelta, thinking.Push(d.Thinking))
			if schema == nil {
				emitText(protocol.EventTextDelta, text.Push(d.Text))
			}
		})
		if in.ObserveRequest != nil && !errors.Is(err, errCostLimit) {
			in.ObserveRequest(provName, model, time.Since(requestStart), resp.Usage)
		}
		emitText(protocol.EventThinkingDelta, thinking.Flush())
		emitText(protocol.EventTextDelta, text.Flush())
		if errors.Is(err, errCostLimit) {
			trace.StopReason = "cost_limit"
			break
		}
		if err != nil {
			trace.Usage.Add(resp.Usage)
			// Recover from malformed/truncated streamed tool arguments without killing the turn.
			if toolErr, ok := errors.AsType[*llm.InvalidToolArgsError](err); ok && invalidToolRetries < 2 && !state.Exhausted() {
				invalidToolRetries++
				toolCorrection = []protocol.Message{{
					Role:    protocol.RoleUser,
					Content: fmt.Sprintf("Your previous tool call failed JSON argument decoding (%s). Re-issue the tool call with a valid JSON object for arguments, or respond directly if you are done.", toolErr.Error()),
				}}
				step--
				continue
			}
			// On context overflow, attempt emergency compaction once and retry step.
			if apiErr, ok := errors.AsType[*llm.APIError](err); ok && !retriedOverflow && apiErr.Kind == llm.ErrKindContextOverflow {
				retriedOverflow = true
				if newHead, cErr := e.compact(turnCtx, sess.ID, send); cErr == nil && newHead != "" && newHead != headID {
					headID = newHead
					previousInput = 0
					step--
					continue
				}
			}
			return e.finishTurn(turnCtx, trace, send, err)
		}
		toolCorrection = nil

		previousInput = resp.Usage.InputTokens
		trace.Usage.Add(resp.Usage)
		send(protocol.EventUsage, protocol.UsagePayload(resp.Usage, trace.Usage.CostUSD))

		if schema != nil && len(resp.ToolCalls) == 0 {
			if err := validateOutput(schema, resp.Text); err != nil {
				if correction != nil || state.Exhausted() {
					return e.finishTurn(turnCtx, trace, send, err)
				}
				correction = []protocol.Message{{Role: protocol.RoleAssistant, Content: resp.Text}, {Role: protocol.RoleUser, Content: "Correct the JSON and return only the result. Validation error: " + err.Error()}}
				step--
				continue
			}
			validOutput = true
			send(protocol.EventTextDelta, protocol.TextPayload(resp.Text))
		}
		// Persist assistant message.
		asstMsg := protocol.Message{
			ID:        uuid.New().String(),
			ParentID:  headID,
			SessionID: sess.ID,
			Role:      protocol.RoleAssistant,
			Content:   resp.Text,
			Thinking:  resp.Thinking, Metadata: resp.Metadata,
			ToolCalls: resp.ToolCalls,
			CreatedAt: time.Now().UTC(),
		}
		if err := e.store.AppendMessage(turnCtx, asstMsg); err != nil {
			return e.finishTurn(turnCtx, trace, send, err)
		}
		headID = asstMsg.ID

		if len(resp.ToolCalls) == 0 {
			if sess.AgentProfile != "" && strings.TrimSpace(resp.Text) == "" {
				return e.finishTurn(turnCtx, trace, send, errors.New("subagent returned an empty report"))
			}
			trace.StopReason, err = protocol.ParseStopReason(cmp.Or(resp.StopReason, "end_turn"))
			if err != nil {
				trace.StopReason = "other"
			}
			if state.Exhausted() {
				trace.StopReason = "cost_limit"
			}
			break
		}
		results, toolTraces := e.executeToolBatch(turnCtx, sess.ID, turnID, headID, resp.ToolCalls, in, send)
		trace.Tools = append(trace.Tools, toolTraces...)
		loopStopped := false
		for i, tr := range results {
			toolMsg := protocol.Message{
				ID:        uuid.New().String(),
				ParentID:  headID,
				SessionID: sess.ID,
				Role:      protocol.RoleTool,
				ToolRes:   &tr,
				CreatedAt: time.Now().UTC(),
			}
			persistCtx, stop := context.WithTimeout(context.WithoutCancel(turnCtx), 5*time.Second)
			err := e.store.AppendMessage(persistCtx, toolMsg)
			stop()
			if err != nil {
				return e.finishTurn(turnCtx, trace, send, err)
			}
			headID = toolMsg.ID

			raw, marshalErr := json.Marshal([]any{tr.Name, resp.ToolCalls[i].Arguments, tr.IsError, tr.Content, tr.Images}, json.Deterministic(true))
			if marshalErr != nil {
				continue
			}
			sig := sha256.Sum256(raw)
			recent = append(recent, sig)
			if len(recent) > 12 {
				recent = recent[1:]
			}
			repeats := 0
			for _, prev := range recent {
				if prev == sig {
					repeats++
				}
			}
			loopStopped = loopStopped || repeats >= 4
		}
		if state.Exhausted() {
			trace.StopReason = "cost_limit"
			send(protocol.EventNotice, map[string]any{"message": "Reached cost budget"})
			break
		}
		if turnCtx.Err() != nil {
			trace.StopReason = "cancelled"
			break
		}
		if loopStopped {
			trace.StopReason = "loop_detected"
			send(protocol.EventNotice, map[string]any{"message": "Stopped turn due to repeated tool calls without progress"})
			break
		}
	}
	if trace.StopReason == "" {
		trace.StopReason = "max_turns"
		send(protocol.EventNotice, map[string]any{"message": fmt.Sprintf("Reached maximum turns (%d)", maxTurns)})
	}

	if e.plugins != nil {
		e.plugins.RunHooks(turnCtx, "stop", map[string]any{
			"session_id":  sess.ID,
			"stop_reason": string(trace.StopReason),
		})
	}
	if !validOutput {
		return e.finishTurn(turnCtx, trace, send, fmt.Errorf("no valid schema output: %s", trace.StopReason))
	}
	return e.finishTurn(turnCtx, trace, send, nil)
}

func (e *Engine) finishTurn(ctx context.Context, trace protocol.TurnTrace, send func(protocol.EventType, map[string]any), err error) (protocol.TurnTrace, error) {
	trace.FinishedAt = time.Now().UTC()
	trace.DurationMS = trace.FinishedAt.Sub(trace.StartedAt).Milliseconds()
	if err != nil {
		trace.Error = err.Error()
		if ctx.Err() != nil {
			trace.StopReason = "cancelled"
		}
		if trace.StopReason == "" {
			trace.StopReason = "error"
		}
		if send != nil {
			send(protocol.EventError, map[string]any{"error": err.Error()})
		}
	}
	trace.UserInput = strings.ToValidUTF8(trace.UserInput, "\uFFFD")
	trace.Error = strings.ToValidUTF8(trace.Error, "\uFFFD")
	for i := range trace.Tools {
		trace.Tools[i].Error = strings.ToValidUTF8(trace.Tools[i].Error, "\uFFFD")
	}
	if e.redactor != nil {
		trace.UserInput, _ = e.redactor.RedactString(trace.UserInput)
		trace.Error, _ = e.redactor.RedactString(trace.Error)
		if err != nil && trace.Error != err.Error() {
			err = errors.New(trace.Error)
		}
		for i := range trace.Tools {
			t := &trace.Tools[i]
			t.Args = e.redactor.RedactMap(t.Args)
			t.Error, _ = e.redactor.RedactString(t.Error)
		}
	}
	persisted := true
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if saveErr := e.store.SaveTrace(persistCtx, trace); saveErr != nil {
		persisted = false
		msg := strings.ToValidUTF8(saveErr.Error(), "\uFFFD")
		if e.redactor != nil {
			msg, _ = e.redactor.RedactString(msg)
		}
		slog.Error("persist turn trace failed", "session_id", trace.SessionID, "turn_id", trace.TurnID, "operation", "save_trace", "error", msg)
		if send != nil {
			send(protocol.EventError, map[string]any{
				"operation":  "save_trace",
				"session_id": trace.SessionID,
				"turn_id":    trace.TurnID,
				"error":      msg,
			})
		}
		if err == nil {
			err = fmt.Errorf("persist turn trace: %s", msg)
		}
	}
	if send != nil {
		send(protocol.EventDone, map[string]any{
			"stop_reason":     string(trace.StopReason),
			"steps":           trace.Steps,
			"duration_ms":     trace.DurationMS,
			"usage":           trace.Usage,
			"trace_persisted": persisted,
		})
	}
	return trace, err
}

// runtimePromptBlock tells the model which approval/sandbox rules are active.
// It is descriptive only; enforcement remains in PolicyEngine and the tool gate.
func runtimePromptBlock(mode, sandbox string, readOnly bool) string {
	mode = cmp.Or(mode, "auto")
	desc := config.PermissionModeDescription(mode)
	if desc == "" {
		desc = "Use the configured approval policy."
	}
	sandbox = cmp.Or(sandbox, "off")
	var b strings.Builder
	b.WriteString("# Runtime context\n")
	fmt.Fprintf(&b, "Permission mode: %s — %s\n", mode, desc)
	fmt.Fprintf(&b, "Sandbox: %s.\n", sandbox)
	if readOnly || config.IsReadOnlyMode(mode) {
		b.WriteString("Read-only turn: yes. Do not request mutating or exec tools.\n")
	} else {
		b.WriteString("Read-only turn: no.\n")
	}
	b.WriteString("The runtime enforces these rules. Do not attempt to bypass approvals, deny rules, or protected paths.\n")
	return b.String()
}
