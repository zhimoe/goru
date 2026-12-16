package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/core/engine"
	"github.com/zhimoe/mote/internal/llm"
	"github.com/zhimoe/mote/internal/protocol"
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

type capturingProvider struct {
	requests []llm.Request
}

func (p *capturingProvider) Name() string { return "mock" }
func (p *capturingProvider) Stream(_ context.Context, r llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	p.requests = append(p.requests, r)
	return llm.Response{Text: "ok"}, nil
}

func TestSystemPromptIncludesRuntimeContext(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOTE_CONFIG_DIR", dir)
	provider := &capturingProvider{}
	rt, err := New(t.Context(), Options{
		Workspace: dir, InMemoryStore: true, DisableMCP: true,
		ApprovalMode: "auto", CustomProvider: provider,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "s1", Prompt: "hello"}, nil); err != nil {
		t.Fatal(err)
	}
	sys := provider.requests[len(provider.requests)-1].System
	for _, want := range []string{"# Working style", "Batch independent read-only calls", "workspace-local temp directory", "avoid redundant verification calls", "Permission mode: auto", "Sandbox: workspace-write", "Read-only turn: no"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("system prompt missing %q:\n%s", want, sys)
		}
	}

	if err := rt.Policy.SetSessionMode("s2", "plan"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "s2", Prompt: "plan"}, nil); err != nil {
		t.Fatal(err)
	}
	sys = provider.requests[len(provider.requests)-1].System
	for _, want := range []string{"Permission mode: plan", "Read-only turn: yes"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("plan system prompt missing %q:\n%s", want, sys)
		}
	}

	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "s3", Prompt: "bad", ApprovalMode: "read-only"}, nil); err == nil {
		t.Fatal("legacy approval mode must be rejected")
	}
}

func TestNestedEventsAndProfile(t *testing.T) {
	for _, name := range []string{"codemode", "spawn_agent"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("MOTE_CONFIG_DIR", dir)
			if err := os.Mkdir(filepath.Join(dir, "agents"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "agents", "limited.md"), []byte("---\nmodel: cheap\nallowed_tools: [read_file]\nmax_turns: 1\n---\nReview"), 0600); err != nil {
				t.Fatal(err)
			}
			provider := &contractProvider{first: protocol.ToolCall{ID: "outer", Name: name, Arguments: map[string]any{"profile": "limited", "task": "test", "code": `return callTool("update_plan", { items: [{ title:"test",status:"completed" }] });`}}}
			rt, err := New(t.Context(), Options{Workspace: t.TempDir(), InMemoryStore: true, ApprovalMode: "yolo", DisableMCP: true, CustomProvider: provider})
			if err != nil {
				t.Fatal(err)
			}
			defer rt.Close()
			seen := map[protocol.EventType]bool{}
			trace, err := rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "s", TurnID: "t", Prompt: "test"}, func(ev protocol.Event) {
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
				if len(trace.Tools) != 1 || !strings.Contains(trace.Tools[0].Error, "max_turns") {
					t.Fatalf("incomplete child reported success: %+v", trace.Tools)
				}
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

func TestDefaultDeferredToolsAndActivation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOTE_CONFIG_DIR", dir)
	provider := &capturingProvider{}
	rt, err := New(t.Context(), Options{
		Workspace: dir, InMemoryStore: true, DisableMCP: true,
		ApprovalMode: "auto", CustomProvider: provider,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	active, deferred := rt.Registry.ListNames()
	if len(active) > 14 {
		t.Fatalf("expected lean default active tool set (<=14), got %d: %v", len(active), active)
	}
	if len(deferred) == 0 {
		t.Fatalf("expected low-frequency tools to be deferred by default")
	}

	// Headless-style turn (no AskHook, mode=auto) excludes ask_question and update_plan.
	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "s-auto", Prompt: "hi"}, nil); err != nil {
		t.Fatal(err)
	}
	hasTool := func(specs []protocol.ToolSpec, name string) bool {
		for _, s := range specs {
			if s.Name == name {
				return true
			}
		}
		return false
	}
	autoSpecs := provider.requests[len(provider.requests)-1].Tools
	for _, hidden := range []string{"browser", "codemode", "web_search", "bash_output", "ask_question", "update_plan"} {
		if hasTool(autoSpecs, hidden) {
			t.Errorf("expected %q to be deferred in default auto turn", hidden)
		}
	}

	// Interactive turns activate the live checklist and question tools.
	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{
		SessionID: "s-interactive",
		Prompt:    "hi",
		AskHook: protocol.AskHookFunc(func(context.Context, protocol.AskRequest) (protocol.AskResponse, error) {
			return protocol.AskResponse{}, nil
		}),
	}, nil); err != nil {
		t.Fatal(err)
	}
	interactiveSpecs := provider.requests[len(provider.requests)-1].Tools
	if !hasTool(interactiveSpecs, "update_plan") || !hasTool(interactiveSpecs, "ask_question") {
		t.Fatalf("expected interactive turn to activate update_plan and ask_question")
	}

	// Plan mode activates update_plan; interactive AskHook activates ask_question.
	if _, err := rt.RunTurn(t.Context(), engine.TurnInput{
		SessionID:    "s-plan",
		Prompt:       "plan it",
		ApprovalMode: "plan",
		AskHook: protocol.AskHookFunc(func(context.Context, protocol.AskRequest) (protocol.AskResponse, error) {
			return protocol.AskResponse{}, nil
		}),
	}, nil); err != nil {
		t.Fatal(err)
	}
	planSpecs := provider.requests[len(provider.requests)-1].Tools
	if !hasTool(planSpecs, "update_plan") || !hasTool(planSpecs, "ask_question") {
		t.Fatalf("expected plan + interactive turn to activate update_plan and ask_question")
	}
}
