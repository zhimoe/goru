package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/llm"
	"github.com/zhimoe/goru/internal/protocol"
)

type contractProvider struct {
	calls []llm.Request
	first protocol.ToolCall
}

func (p *contractProvider) Name() string { return "mock" }
func (p *contractProvider) Stream(_ context.Context, r llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	p.calls = append(p.calls, r)
	if len(p.calls) == 1 {
		return llm.Response{ToolCalls: []protocol.ToolCall{p.first}}, nil
	}
	if len(p.calls) == 2 && p.first.Name == "spawn_agent" {
		return llm.Response{ToolCalls: []protocol.ToolCall{{ID: "bad", Name: "write_file", Arguments: map[string]any{"path": "bad", "content": "x"}}}}, nil
	}
	return llm.Response{Text: "done"}, nil
}
func TestNestedEventsAndProfile(t *testing.T) {
	for _, name := range []string{"codemode", "spawn_agent"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("GORU_CONFIG_DIR", dir)
			if err := os.Mkdir(filepath.Join(dir, "agents"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "agents", "limited.md"), []byte("---\nmodel: cheap\nallowed_tools: [read_file]\nmax_turns: 1\n---\nReview"), 0600); err != nil {
				t.Fatal(err)
			}
			provider := &contractProvider{first: protocol.ToolCall{ID: "outer", Name: name, Arguments: map[string]any{"profile": "limited", "task": "test", "code": `return callTool("update_plan", { items: [{ title:"test",status:"completed" }] });`}}}
			rt, err := New(t.Context(), Options{Workspace: t.TempDir(), InMemoryStore: true, ApprovalMode: "full-auto", DisableMCP: true, CustomProvider: provider})
			if err != nil {
				t.Fatal(err)
			}
			defer rt.Close()
			seen := map[protocol.EventType]bool{}
			_, err = rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "s", TurnID: "t", Prompt: "test"}, func(ev protocol.Event) {
				if ev.Type == protocol.EventPlanUpdated || ev.Payload["tool_name"] == "update_plan" || ev.Payload["tool_name"] == "write_file" {
					if ev.TurnID != "t" || ev.SessionID != "s" || ev.Timestamp.IsZero() {
						t.Error("invalid event identity", ev)
					}
					seen[ev.Type] = true
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			if name == "codemode" {
				if !seen[protocol.EventPlanUpdated] || !seen[protocol.EventToolCallStart] || !seen[protocol.EventToolCallResult] {
					t.Error("missing inner events", seen)
				}
			} else {
				if len(provider.calls) != 3 || provider.calls[1].Model != "cheap" || len(provider.calls[1].Tools) != 1 || provider.calls[1].Tools[0].Name != "read_file" {
					t.Errorf("wrong child model, tools or max_turns (calls %d)", len(provider.calls))
				}
				if _, err := os.Stat(filepath.Join(rt.Config.Workspace, "bad")); !os.IsNotExist(err) {
					t.Fatal("disallowed tool executed")
				}
				if !seen[protocol.EventToolCallResult] {
					t.Error("missing denial")
				}
			}
		})
	}
}
