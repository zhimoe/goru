package headless_test

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/core/runtime"
	"github.com/zhimoe/mote/internal/llm"
	"github.com/zhimoe/mote/internal/transport/headless"
)

type recordingProvider struct {
	requests []llm.Request
}

func (p *recordingProvider) Name() string { return "recording" }
func (p *recordingProvider) Stream(_ context.Context, req llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	p.requests = append(p.requests, req)
	return llm.Response{Text: "ok", StopReason: "end_turn"}, nil
}

func TestHeadlessSessionSettingsDoNotLeak(t *testing.T) {
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	t.Setenv("DEEPSEEK_API_KEY", "sk-headless-session-test")
	provider := &recordingProvider{}
	rt, err := runtime.New(t.Context(), runtime.Options{
		Workspace: t.TempDir(), InMemoryStore: true, DisableMCP: true,
		ApprovalMode: "auto", CustomProvider: provider,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	a, err := rt.NewSession(t.Context(), "A")
	if err != nil {
		t.Fatal(err)
	}
	b, err := rt.NewSession(t.Context(), "B")
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.SwitchSessionModel(a.ID, "deepseek", "deepseek-flash"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SetThinkingLevel(a.ID, "low"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SetThinkingLevel(b.ID, "high"); err != nil {
		t.Fatal(err)
	}
	if err := rt.SetSessionDisabledTools(t.Context(), a.ID, []string{"glob"}); err != nil {
		t.Fatal(err)
	}

	run := func(sessionID string) {
		t.Helper()
		if _, err := headless.Run(t.Context(), rt, headless.Options{
			SessionID: sessionID, Prompt: "hi", OutputFormat: "json",
			Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
		}); err != nil {
			t.Fatalf("headless run %s: %v", sessionID, err)
		}
	}
	run(a.ID)
	run(b.ID)
	if len(provider.requests) != 2 {
		t.Fatalf("requests = %d", len(provider.requests))
	}
	if req := provider.requests[0]; req.Model != "deepseek-flash" || req.ReasoningEffort != "low" {
		t.Fatalf("session A request = model %q effort %q", req.Model, req.ReasoningEffort)
	} else {
		for _, spec := range req.Tools {
			if spec.Name == "glob" {
				t.Fatalf("session A request exposed disabled glob tool")
			}
		}
	}
	if req := provider.requests[1]; req.Model != "deepseek-flash" || req.ReasoningEffort != "high" {
		t.Fatalf("session B request = model %q effort %q", req.Model, req.ReasoningEffort)
	} else {
		names := make([]string, 0, len(req.Tools))
		for _, spec := range req.Tools {
			names = append(names, spec.Name)
		}
		if !slices.Contains(names, "glob") {
			t.Fatalf("session B lost default tools: %v", names)
		}
	}
}
