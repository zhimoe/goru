package goru

import (
	"context"

	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/tools"
)

// Options configures an embedded Goru Agent instance.
type Options = runtime.Options

// Event is a streaming agent event.
type Event = protocol.Event

// TurnTrace captures metrics and tool executions for a turn.
type TurnTrace = protocol.TurnTrace

// ApprovalHook handles interactive or programmatic tool approval.
type ApprovalHook = protocol.ApprovalHook

// ApprovalRequest describes a tool call awaiting approval.
type ApprovalRequest = protocol.ApprovalRequest

// ApprovalDecision is the outcome of an approval request.
type ApprovalDecision = protocol.ApprovalDecision

// Agent is the public Go SDK facade for embedding the Goru Agent kernel.
type Agent struct {
	rt *runtime.Runtime
}

// New initializes a new embedded Goru Agent kernel.
func New(ctx context.Context, opts Options) (*Agent, error) {
	rt, err := runtime.New(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &Agent{rt: rt}, nil
}

// RegisterTool adds a custom Go tool to the embedded agent.
func (a *Agent) RegisterTool(t tools.Tool) {
	a.rt.Registry.Register(t)
}

// RunTurn executes a prompt in sessionID, streaming events to emit.
func (a *Agent) RunTurn(ctx context.Context, sessionID, prompt string, approval ApprovalHook, emit func(Event)) (TurnTrace, error) {
	return a.rt.RunTurn(ctx, engine.TurnInput{
		SessionID:    sessionID,
		Prompt:       prompt,
		ApprovalHook: approval,
	}, emit)
}

// Steer injects a mid-turn instruction into an active session.
func (a *Agent) Steer(sessionID, instruction string) {
	a.rt.Engine.Steer(sessionID, instruction)
}

// Cancel aborts an active turn in sessionID.
func (a *Agent) Cancel(sessionID string) bool {
	return a.rt.Engine.Cancel(sessionID)
}

// Close shuts down the agent runtime and all child processes.
func (a *Agent) Close() error {
	return a.rt.Close()
}
