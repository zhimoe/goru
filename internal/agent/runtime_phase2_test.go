package agent

import (
	"context"
	"iter"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"google.golang.org/adk/v2/model"
	adksession "google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/permissions"
	"github.com/zhimoe/aglet/internal/plan"
)

type planLLM struct {
	mu    sync.Mutex
	calls int
}

func (f *planLLM) Name() string { return "plan-fake" }

func (f *planLLM) GenerateContent(_ context.Context, _ *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		f.mu.Lock()
		f.calls++
		n := f.calls
		f.mu.Unlock()
		if n == 1 {
			yield(&model.LLMResponse{
				Content: &genai.Content{Role: "model", Parts: []*genai.Part{{
					FunctionCall: &genai.FunctionCall{
						ID: "plan_1", Name: "update_plan",
						Args: map[string]any{"plan": []any{
							map[string]any{"step": "inspect", "status": "in_progress"},
							map[string]any{"step": "answer", "status": "pending"},
						}},
					},
				}}},
				TurnComplete: true,
			}, nil)
			return
		}
		yield(&model.LLMResponse{
			Content:      &genai.Content{Role: "model", Parts: []*genai.Part{{Text: "plan ready"}}},
			TurnComplete: true,
		}, nil)
	}
}

func TestRuntimePlanAndSessionSwitch(t *testing.T) {
	cfg := config.Defaults()
	cfg.Workspace = t.TempDir()
	cfg.SessionDB = filepath.Join(t.TempDir(), "sessions.db")
	cfg.MCPServers = map[string]config.MCPServerConfig{}
	cfg.Agent.MaxLLMCalls = 10
	policy := permissions.NewPolicy(cfg.Permissions)
	llm := &planLLM{}
	rt, err := New(context.Background(), cfg, Options{
		Profile: "deepseek", Workspace: cfg.Workspace, Policy: policy, ModelLLM: llm,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	var planEvents []plan.Step
	if err := rt.Run(context.Background(), "make a plan", func(ev Event) {
		if ev.Type == EventPlan {
			planEvents = ev.Plan
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(planEvents) != 2 || !slices.ContainsFunc(planEvents, func(s plan.Step) bool { return s.Status == plan.StatusInProgress }) {
		t.Fatalf("plan events = %#v", planEvents)
	}
	oldID := rt.SessionID()
	newID, err := rt.SetSession(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if newID == oldID {
		t.Fatal("expected a new session id")
	}
	history, err := rt.HistoryFor(context.Background(), oldID)
	if err != nil {
		t.Fatal(err)
	}
	foundUser := false
	foundPlan := false
	for _, ev := range history {
		if ev.Type == EventPlan && slices.Equal(ev.Plan, planEvents) {
			foundPlan = true
		}
		if ev.Author == "user" && ev.Text == "make a plan" {
			foundUser = true
		}
	}
	if !foundUser || !foundPlan {
		t.Fatalf("history missing original user message or plan: %#v", history)
	}
	infos, err := rt.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) < 2 {
		t.Fatalf("infos = %#v", infos)
	}
	foundPreview := false
	for _, in := range infos {
		if in.ID == oldID && in.Preview == "make a plan" {
			foundPreview = true
		}
	}
	if !foundPreview {
		t.Fatalf("preview missing: %#v", infos)
	}
}

func TestHistoryReportsMalformedSavedPlan(t *testing.T) {
	cfg := phase3Config(t)
	rt, err := New(t.Context(), cfg, Options{ModelLLM: &planLLM{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	if err := rt.Run(t.Context(), "make a plan", nil); err != nil {
		t.Fatal(err)
	}

	sess, err := rt.store.Get(t.Context(), rt.SessionID())
	if err != nil {
		t.Fatal(err)
	}
	bad := adksession.NewEvent(t.Context(), "malformed-plan")
	bad.Author = "aglet"
	bad.Content = genai.NewContentFromParts([]*genai.Part{{
		FunctionResponse: &genai.FunctionResponse{
			Name:     "update_plan",
			Response: map[string]any{"plan": []any{map[string]any{"step": "broken", "status": 123}}},
		},
	}}, genai.RoleUser)
	if err := rt.store.Service.AppendEvent(t.Context(), sess, bad); err != nil {
		t.Fatal(err)
	}

	history, err := rt.History(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(history, func(ev Event) bool {
		return ev.Type == EventNotice && strings.Contains(ev.Text, bad.ID)
	}) {
		t.Fatalf("missing warning for malformed event %s", bad.ID)
	}
	if last := history[len(history)-1]; last.Type != EventPlan || len(last.Plan) != 2 || last.Plan[0].Step != "inspect" {
		t.Fatalf("history did not retain the previous valid plan: %+v", last)
	}
}
