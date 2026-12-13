package runtime

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/llm"
	"github.com/zhimoe/goru/internal/protocol"
)

type backgroundProvider struct {
	mu    sync.Mutex
	calls map[string]int
}

func (p *backgroundProvider) Name() string { return "background-mock" }
func (p *backgroundProvider) Stream(_ context.Context, req llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	last := ""
	for _, m := range req.Messages {
		if m.Role == protocol.RoleUser && strings.TrimSpace(m.Content) != "" {
			last = m.Content
		}
	}
	if p.calls == nil {
		p.calls = map[string]int{}
	}
	p.calls[last]++
	if strings.Contains(last, "parent") && p.calls[last] == 1 {
		return llm.Response{ToolCalls: []protocol.ToolCall{{
			ID: "spawn", Name: "spawn_agent",
			Arguments: map[string]any{"task": "child task", "background": true},
		}}}, nil
	}
	return llm.Response{Text: last + " done", StopReason: "end_turn"}, nil
}

func TestBackgroundSubagentLifecycle(t *testing.T) {
	t.Setenv("GORU_CONFIG_DIR", t.TempDir())
	provider := &backgroundProvider{calls: map[string]int{}}
	rt, err := New(t.Context(), Options{
		Workspace: t.TempDir(), InMemoryStore: true, DisableMCP: true,
		ApprovalMode: "yolo", CustomProvider: provider,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "parent", Prompt: "parent task"}, nil); err != nil {
		t.Fatal(err)
	}
	agents, err := rt.ListAgents(t.Context(), "parent")
	if err != nil || len(agents) != 1 {
		t.Fatalf("agents = %+v, %v", agents, err)
	}
	childID := agents[0].ID
	deadline := time.Now().Add(3 * time.Second)
	var report string
	for time.Now().Before(deadline) {
		if !rt.AgentRunning(childID) {
			_, msgs, err := rt.AgentReport(t.Context(), "parent", childID)
			if err == nil {
				for _, msg := range msgs {
					if msg.Role == protocol.RoleAssistant && strings.Contains(msg.Content, "child task done") {
						report = msg.Content
					}
				}
			}
			if report != "" {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if report == "" {
		t.Fatal("background child did not produce a report")
	}
}
