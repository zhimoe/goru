package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zhimoe/mote/internal/core/engine"
	"github.com/zhimoe/mote/internal/llm"
	"github.com/zhimoe/mote/internal/protocol"
)

type budgetProvider struct {
	calls         atomic.Int32
	blockChildren bool
}

func (p *budgetProvider) Name() string { return "budget" }
func (p *budgetProvider) Stream(ctx context.Context, r llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	resp := llm.Response{Usage: protocol.Usage{CostUSD: 1}}
	if p.calls.Add(1) == 1 {
		for _, id := range []string{"one", "two"} {
			resp.ToolCalls = append(resp.ToolCalls, protocol.ToolCall{ID: id, Name: "spawn_agent", Arguments: map[string]any{"task": id, "background": true}})
		}
	} else if p.blockChildren && r.Messages[0].Content != "parent" {
		<-ctx.Done()
		return llm.Response{}, ctx.Err()
	} else {
		resp.Text = "done"
	}
	return resp, nil
}

func TestSharedBackgroundBudget(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	t.Setenv("MOTE_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"agent":{"max_cost_usd":2}}`), 0600); err != nil {
		t.Fatal(err)
	}
	p := &budgetProvider{}
	opts := Options{Workspace: t.TempDir(), DisableMCP: true, CustomProvider: p}
	rt, err := New(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	trace, runErr := rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "root", Prompt: "parent"}, nil)
	rt.agentWG.Wait()
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	if runErr != nil || trace.StopReason != "cost_limit" || p.calls.Load() != 2 {
		t.Fatalf("calls=%d trace=%+v err=%v", p.calls.Load(), trace, runErr)
	}
	// One request remains after spawning. Either the parent or a background
	// child can take it, but it must be billed to exactly one trace.
	rt, err = New(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	sessions, err := rt.Store.ListSessions(t.Context(), 0)
	if err != nil || len(sessions) < 2 {
		t.Fatal(sessions, err)
	}
	var cost float64
	for _, s := range sessions {
		usage, n, err := rt.SessionUsage(t.Context(), s.ID)
		if err != nil || n != 1 {
			t.Fatal(n, err)
		}
		cost += usage.CostUSD
	}
	if cost != 2 {
		t.Fatalf("persisted total %v", cost)
	}
}

func TestParallelAgentLimit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOTE_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"agent":{"max_parallel_agents":1}}`), 0600); err != nil {
		t.Fatal(err)
	}
	rt, err := New(t.Context(), Options{Workspace: t.TempDir(), DisableMCP: true, InMemoryStore: true, CustomProvider: &budgetProvider{blockChildren: true}})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	tr, err := rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "root", Prompt: "parent"}, nil)
	if err != nil || len(tr.Tools) != 2 || !strings.Contains(tr.Tools[1].Error, "parallel subagent limit") {
		t.Fatal(tr, err)
	}
	children, err := rt.ListAgents(t.Context(), "root")
	if err != nil || len(children) != 1 {
		t.Fatal(children, err)
	}
	if ok, err := rt.StopAgent(t.Context(), "root", children[0].ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	rt.agentWG.Wait()
	if rt.AgentRunning(children[0].ID) {
		t.Fatal("still running after stop")
	}
}
