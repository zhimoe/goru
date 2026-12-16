package runtime

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhimoe/mote/internal/core/engine"
	"github.com/zhimoe/mote/internal/llm"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/security"
	"github.com/zhimoe/mote/internal/store"
)

type messageProvider struct {
	auto    bool
	childID string
}

func (*messageProvider) Name() string { return "messages" }
func (p *messageProvider) Stream(ctx context.Context, req llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	last := req.Messages[len(req.Messages)-1]
	call := func(name string, args map[string]any) (llm.Response, error) {
		return llm.Response{ToolCalls: []protocol.ToolCall{{ID: fmt.Sprintf("c%d", len(req.Messages)), Name: name, Arguments: args}}}, nil
	}
	if last.Role == protocol.RoleUser {
		switch last.Content {
		case "parent":
			return call("spawn_agent", map[string]any{"task": "child", "profile": "explore", "background": true})
		case "child":
			return call("ask_parent", map[string]any{"question": "Which directory?"})
		case "narrow":
			if len(req.Tools) != 1 || req.Tools[0].Name != "read_file" || !strings.Contains(req.System, "Permission mode: plan") {
				return llm.Response{}, errors.New("follow-up lost tool or mode ceiling")
			}
			return llm.Response{Text: "result fixture-secret", Thinking: "hidden"}, nil
		case "follow-up":
			if !strings.Contains(req.System, "Read-only turn: yes") {
				return llm.Response{}, errors.New("lost read-only scope")
			}
			return llm.Response{Text: "second result"}, nil
		}
	}
	res := last.ToolRes
	if res == nil {
		return llm.Response{}, errors.New("missing tool result")
	}
	if res.Name == "ask_parent" {
		if res.IsError || !strings.Contains(res.Content, "src") {
			return llm.Response{}, fmt.Errorf("invalid answer %s", res.Content)
		}
		return llm.Response{Text: "first result", Thinking: "hidden"}, nil
	}
	if !p.auto {
		return llm.Response{Text: "parent finished"}, nil
	}
	if res.IsError {
		return llm.Response{}, fmt.Errorf("%s: %s", res.Name, res.Content)
	}
	raw := []byte(security.StripUntrustedFrame(res.Content))
	switch res.Name {
	case "spawn_agent":
		return call("list_agents", map[string]any{})
	case "list_agents":
		var agents []AgentSnapshot
		if err := json.Unmarshal(raw, &agents); err != nil || len(agents) != 1 {
			return llm.Response{}, fmt.Errorf("list: %s", raw)
		}
		p.childID = agents[0].ID
	case "wait_agent":
		var s AgentSnapshot
		if err := json.Unmarshal(raw, &s); err != nil {
			return llm.Response{}, err
		}
		if s.ID != p.childID {
			return llm.Response{}, errors.New("wrong child")
		}
		switch {
		case s.Question == "Which directory?":
			return call("answer_agent", map[string]any{"agent_id": s.ID, "question_id": s.QuestionID, "answer": "src"})
		case s.Report == "first result":
			return call("send_agent", map[string]any{"agent_id": s.ID, "message": "follow-up"})
		case s.Report == "second result":
			return llm.Response{Text: "parent finished"}, nil
		default:
			return llm.Response{}, fmt.Errorf("unexpected status %s", raw)
		}
	case "answer_agent", "send_agent":
	default:
		return llm.Response{}, errors.New("unexpected tool")
	}
	return call("wait_agent", map[string]any{"agent_id": p.childID, "timeout_ms": 3000})
}

func messageOptions(t *testing.T, p llm.Provider) Options {
	t.Helper()
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())
	return Options{Workspace: t.TempDir(), DisableMCP: true, ApprovalMode: "yolo", CustomProvider: p}
}

func TestAgentConversationAndRestart(t *testing.T) {
	p := &messageProvider{auto: true}
	opts := messageOptions(t, p)
	rt, err := New(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "root", Prompt: "parent"}, nil)
	closeErr := rt.Close()
	if err != nil || closeErr != nil || len(tr.Tools) != 7 || tr.StopReason != "end_turn" {
		t.Fatal(tr, err, closeErr)
	}
	reopened, err := New(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.WaitAgent(t.Context(), "root", p.childID, 0)
	if err != nil || got.Status != "completed" || got.Report != "second result" {
		t.Fatal(got, err)
	}
	if err := reopened.SendAgent(t.Context(), "root", p.childID, "follow-up", nil); err != nil {
		t.Fatalf("persisted scope should allow follow-up after restart: %v", err)
	}
	got, err = reopened.WaitAgent(t.Context(), "root", p.childID, 3*time.Second)
	if err != nil || got.Status != "completed" || got.Report != "second result" {
		t.Fatalf("restarted follow-up = %+v, %v", got, err)
	}
}

func TestAgentQuestionOwnership(t *testing.T) {
	rt, err := New(t.Context(), messageOptions(t, &messageProvider{}))
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := rt.RunTurn(ctx, engine.TurnInput{SessionID: "root", Prompt: "parent"}, nil); err != nil {
		t.Fatal(err)
	}
	agents, err := rt.ListAgents(ctx, "root")
	if err != nil || len(agents) != 1 {
		t.Fatal(agents, err)
	}
	id := agents[0].ID
	q, err := rt.WaitAgent(ctx, "root", id, 3*time.Second)
	if err != nil || q.Status != "waiting" || q.QuestionID == "" || q.Report != "" {
		t.Fatal(q, err)
	}
	if _, err := rt.WaitAgent(ctx, "wrong", id, 0); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	if err := rt.AnswerAgent(ctx, "wrong", id, q.QuestionID, "src"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	if err := rt.AnswerAgent(ctx, "root", id, "stale", "src"); err == nil {
		t.Fatal("accepted stale answer")
	}
	if err := rt.SendAgent(ctx, "wrong", id, "follow-up", nil); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	if err := rt.SendAgent(ctx, "root", id, "follow-up", nil); !errors.Is(err, engine.ErrSessionBusy) {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if rt.AnswerAgent(ctx, "root", id, q.QuestionID, "src") == nil {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("answers accepted: %d", wins.Load())
	}
	got, err := rt.WaitAgent(ctx, "root", id, 3*time.Second)
	if err != nil || got.Report != "first result" || got.QuestionID != "" {
		t.Fatal(got, err)
	}
	if _, err := rt.SetSessionMode(ctx, "root", "plan"); err != nil {
		t.Fatal(err)
	}
	rt.Redactor.AddSecrets("fixture-secret")
	if err := rt.SendAgent(ctx, "root", id, "narrow", []string{"read_file"}); err != nil {
		t.Fatal(err)
	}
	got, err = rt.WaitAgent(ctx, "root", id, 3*time.Second)
	if err != nil || got.Status != "completed" || got.Report != "result [REDACTED]" {
		t.Fatal(got, err)
	}
}

func TestAgentWaitTimeoutAndStop(t *testing.T) {
	p := &blockingChild{started: make(chan struct{}), finished: make(chan struct{})}
	rt, err := New(t.Context(), messageOptions(t, p))
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := rt.RunTurn(ctx, engine.TurnInput{SessionID: "root", Prompt: "parent task", ApprovalMode: "plan"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	agents, err := rt.ListAgents(ctx, "root")
	if err != nil || len(agents) != 1 {
		t.Fatal(agents, err)
	}
	id := agents[0].ID
	got, err := rt.WaitAgent(ctx, "root", id, time.Millisecond)
	if err != nil || !got.TimedOut || got.Status != "running" {
		t.Fatal(got, err)
	}
	if ok, err := rt.StopAgent(ctx, "root", id); !ok || err != nil {
		t.Fatal(ok, err)
	}
	got, err = rt.WaitAgent(ctx, "root", id, 3*time.Second)
	if err != nil || got.Status != "cancelled" || got.Report != "" {
		t.Fatal(got, err)
	}
}

func TestOneShotDeniesBackground(t *testing.T) {
	rt, err := New(t.Context(), messageOptions(t, &messageProvider{}))
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	tr, err := rt.RunTurn(t.Context(), engine.TurnInput{SessionID: "root", Prompt: "parent", NoBackground: true}, nil)
	if err != nil || len(tr.Tools) != 1 || !strings.Contains(tr.Tools[0].Error, "background=false") {
		t.Fatal(tr, err)
	}
	agents, err := rt.ListAgents(t.Context(), "root")
	if err != nil || len(agents) != 0 {
		t.Fatal(agents, err)
	}
}

func TestStopAgentWaitingForAnswer(t *testing.T) {
	rt, err := New(t.Context(), messageOptions(t, &messageProvider{}))
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ctx := t.Context()
	if _, err := rt.RunTurn(ctx, engine.TurnInput{SessionID: "root", Prompt: "parent"}, nil); err != nil {
		t.Fatal(err)
	}
	agents, err := rt.ListAgents(ctx, "root")
	if err != nil || len(agents) != 1 {
		t.Fatal(agents, err)
	}
	id := agents[0].ID
	q, err := rt.WaitAgent(ctx, "root", id, 3*time.Second)
	if err != nil || q.Status != "waiting" {
		t.Fatal(q, err)
	}
	if ok, err := rt.StopAgent(ctx, "root", id); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := rt.AnswerAgent(ctx, "root", id, q.QuestionID, "late"); err == nil {
		t.Fatal("delivered answer after cancellation")
	}
	rt.agentWG.Wait()
	s, err := rt.WaitAgent(ctx, "root", id, 0)
	if err != nil || s.Status != "cancelled" || s.QuestionID != "" {
		t.Fatal(s, err)
	}
}
