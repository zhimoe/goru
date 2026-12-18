package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zhimoe/mote/internal/config"
	"github.com/zhimoe/mote/internal/llm"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/store"
	"github.com/zhimoe/mote/internal/tools"
)

func TestTokenEstimationUnicodeAndImages(t *testing.T) {
	ascii := estimateTextTokens(strings.Repeat("a", 400))
	if ascii != 100 {
		t.Fatalf("ascii estimate = %d, want 100", ascii)
	}
	cjk := estimateTextTokens(strings.Repeat("中", 100))
	if cjk != 100 {
		t.Fatalf("cjk estimate = %d, want 100", cjk)
	}
	if cjk <= estimateTextTokens(strings.Repeat("中", 30)) {
		t.Fatal("cjk estimate did not scale")
	}
	img := protocol.Message{Images: []protocol.ImageAttachment{{MIMEType: "image/png", Data: strings.Repeat("A", 1<<20)}}}
	if got := messageTokens(img); got != imageTokenBudget {
		t.Fatalf("image message tokens = %d, want %d (base64 must not count)", got, imageTokenBudget)
	}
}

type truncatingProvider struct {
	calls        int
	reqs         []llm.Request
	limit        int
	firstText    string
	secondText   string
	secondStop   string
	expectHeader string
}

func (p *truncatingProvider) Name() string { return "truncate-mock" }
func (p *truncatingProvider) Stream(_ context.Context, req llm.Request, emit func(llm.Delta)) (llm.Response, error) {
	p.calls++
	p.reqs = append(p.reqs, req)
	if p.calls == 1 {
		if emit != nil && p.firstText != "" {
			emit(llm.Delta{Text: p.firstText})
		}
		return llm.Response{Text: p.firstText, StopReason: "length"}, nil
	}
	if p.expectHeader != "" {
		last := req.Messages[len(req.Messages)-1]
		if !strings.Contains(last.Content, p.expectHeader) {
			return llm.Response{}, fmt.Errorf("continuation prompt missing: %q", last.Content)
		}
	}
	if emit != nil && p.secondText != "" {
		emit(llm.Delta{Text: p.secondText})
	}
	return llm.Response{Text: p.secondText, StopReason: p.secondStop}, nil
}

type boostFallbackProvider struct {
	calls     int
	maxTokens []int
}

func (*boostFallbackProvider) Name() string { return "boost-fallback" }
func (p *boostFallbackProvider) Stream(_ context.Context, req llm.Request, emit func(llm.Delta)) (llm.Response, error) {
	p.calls++
	p.maxTokens = append(p.maxTokens, req.MaxTokens)
	switch p.calls {
	case 1:
		if emit != nil {
			emit(llm.Delta{Text: "partial"})
		}
		return llm.Response{Text: "partial", StopReason: "length"}, nil
	case 2:
		return llm.Response{}, &llm.APIError{Provider: "mock", StatusCode: 400, Kind: llm.ErrKindBadRequest, Message: "max_tokens too large"}
	default:
		if emit != nil {
			emit(llm.Delta{Text: "complete"})
		}
		return llm.Response{Text: "complete", StopReason: "end_turn"}, nil
	}
}

func TestMaxOutputContinuationAndUpgrade(t *testing.T) {
	t.Run("continuation", func(t *testing.T) {
		e, st := newTestEngineWithSQLite(t, t.TempDir())
		prov := &truncatingProvider{firstText: "first part ", secondText: "second part", secondStop: "end_turn", expectHeader: "cut off by the output token limit"}
		e.SetProvider("mock", "model", prov)
		trace, err := e.RunTurn(t.Context(), TurnInput{SessionID: "s-cont", Prompt: "write"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if prov.calls != 2 || trace.StopReason != "end_turn" {
			t.Fatalf("calls=%d stop=%s", prov.calls, trace.StopReason)
		}
		found := false
		for _, tr := range trace.Transitions {
			if tr.Reason == "max_output_continuation" {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing max_output_continuation transition: %+v", trace.Transitions)
		}
		msgs, err := st.ListBranch(t.Context(), "s-cont", "")
		if err != nil || len(msgs) != 3 || msgs[1].Content != "first part " || msgs[2].Content != "second part" {
			t.Fatalf("branch messages: %+v %v", msgs, err)
		}
	})

	t.Run("reasoning-only truncation skips empty assistant turn", func(t *testing.T) {
		e, st := newTestEngineWithSQLite(t, t.TempDir())
		prov := &truncatingProvider{firstText: "", secondText: "finished", secondStop: "end_turn", expectHeader: "before producing a final answer"}
		e.SetProvider("mock", "model", prov)
		trace, err := e.RunTurn(t.Context(), TurnInput{SessionID: "s-empty-trunc", Prompt: "work"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if prov.calls != 2 || trace.StopReason != "end_turn" {
			t.Fatalf("calls=%d stop=%s", prov.calls, trace.StopReason)
		}
		msgs, err := st.ListBranch(t.Context(), "s-empty-trunc", "")
		if err != nil || len(msgs) != 2 || msgs[1].Role != protocol.RoleAssistant || msgs[1].Content != "finished" {
			t.Fatalf("empty assistant turn persisted: %+v %v", msgs, err)
		}
	})

	t.Run("boost rejected falls back", func(t *testing.T) {
		e, _ := newTestEngineWithSQLite(t, t.TempDir())
		e.cfg.Agent.MaxOutputTokensBoost = 500
		e.cfg.Profiles["mock"] = config.ProviderProfile{Provider: config.ProviderOpenAI, Model: "model", MaxTokens: 1000}
		prov := &boostFallbackProvider{}
		e.SetProvider("mock", "model", prov)
		trace, err := e.RunTurn(t.Context(), TurnInput{SessionID: "s-boost-fallback", Prompt: "write"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if prov.calls != 3 || prov.maxTokens[0] != 1000 || prov.maxTokens[1] != 1500 || prov.maxTokens[2] != 1000 {
			t.Fatalf("calls=%d maxTokens=%v", prov.calls, prov.maxTokens)
		}
		if trace.StopReason != "end_turn" {
			t.Fatalf("stop=%s", trace.StopReason)
		}
		found := false
		for _, tr := range trace.Transitions {
			if tr.Reason == "max_output_limit_fallback" {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing fallback transition: %+v", trace.Transitions)
		}
	})

	t.Run("bounded", func(t *testing.T) {
		e, _ := newTestEngineWithSQLite(t, t.TempDir())
		e.cfg.Agent.MaxOutputContinuations = 0
		prov := &truncatingProvider{firstText: "only", secondStop: "end_turn"}
		e.SetProvider("mock", "model", prov)
		trace, err := e.RunTurn(t.Context(), TurnInput{SessionID: "s-bound", Prompt: "write"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if prov.calls != 1 || trace.StopReason != "length" {
			t.Fatalf("calls=%d stop=%s", prov.calls, trace.StopReason)
		}
	})

	t.Run("upgrade", func(t *testing.T) {
		e, _ := newTestEngineWithSQLite(t, t.TempDir())
		e.cfg.Agent.MaxOutputTokensBoost = 500
		e.cfg.Profiles["mock"] = config.ProviderProfile{Provider: config.ProviderOpenAI, Model: "model", MaxTokens: 1000}
		prov := &truncatingProvider{firstText: "first", secondText: "second", secondStop: "end_turn", expectHeader: "cut off by the output token limit"}
		e.SetProvider("mock", "model", prov)
		trace, err := e.RunTurn(t.Context(), TurnInput{SessionID: "s-boost", Prompt: "write"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if prov.calls != 2 || prov.reqs[0].MaxTokens != 1000 || prov.reqs[1].MaxTokens != 1500 {
			t.Fatalf("max tokens: %+v", []int{prov.reqs[0].MaxTokens, prov.reqs[1].MaxTokens})
		}
		found := false
		for _, tr := range trace.Transitions {
			if tr.Reason == "max_output_limit_upgrade" {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing upgrade transition: %+v", trace.Transitions)
		}
	})
}

type failingCompactProvider struct{ calls int }

func (*failingCompactProvider) Name() string { return "failing-compact" }
func (p *failingCompactProvider) Stream(_ context.Context, req llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	p.calls++
	if len(req.Tools) == 0 {
		return llm.Response{}, errors.New("summarizer unavailable")
	}
	return llm.Response{ToolCalls: []protocol.ToolCall{{ID: fmt.Sprintf("c%d", p.calls), Name: "noop"}}}, nil
}

func TestCompactionFailureCircuitBreaker(t *testing.T) {
	e, st := newTestEngineWithSQLite(t, t.TempDir())
	e.cfg.Agent.CompactThreshold = 1
	e.cfg.Agent.CompactMaxFailures = 2
	prov := &failingCompactProvider{}
	e.SetProvider("mock", "model", prov)
	e.registry.Register(&tools.FuncTool{ToolName: "noop", Risk: protocol.RiskRead, ExecuteFn: func(context.Context, map[string]any) (string, error) {
		return strings.Repeat("x", 50), nil
	}})
	trace, err := e.RunTurn(t.Context(), TurnInput{SessionID: "s-compact-fail", Prompt: "work", MaxTurns: 10}, nil)
	if err == nil || !strings.Contains(err.Error(), "context compaction failed 2 times") {
		t.Fatalf("expected compaction circuit breaker error, got %v trace=%+v", err, trace)
	}
	if trace.StopReason != "error" {
		t.Fatalf("stop reason = %s", trace.StopReason)
	}
	reasons := map[string]bool{}
	for _, tr := range trace.Transitions {
		reasons[tr.Reason] = true
	}
	if !reasons["compact_failed"] || !reasons["compact_limit_reached"] {
		t.Fatalf("transitions missing breaker reasons: %+v", trace.Transitions)
	}
	msgs, err := st.ListBranch(t.Context(), "s-compact-fail", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.Kind == "compaction" {
			t.Fatalf("failed compaction wrote a node: %+v", m)
		}
	}
}

type summaryCaptureProvider struct {
	reqs []llm.Request
}

func (*summaryCaptureProvider) Name() string { return "summary-capture" }
func (p *summaryCaptureProvider) Stream(_ context.Context, req llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	p.reqs = append(p.reqs, req)
	return llm.Response{Text: "## Goal\ndurable summary", StopReason: "end_turn"}, nil
}

func TestCompactStructuredTemplateBudgetAndCheckpoint(t *testing.T) {
	e, st := newTestEngineWithSQLite(t, t.TempDir())
	e.cfg.Agent.CompactMaxTokens = 2048
	e.cfg.Agent.CompactInputChars = 4000
	prov := &summaryCaptureProvider{}
	e.SetProvider("mock", "model", prov)
	e.SetCheckpointSource(func(context.Context, string) string {
		return "Recent files: a.go, b.go\nBackground jobs: job-1 (go test)"
	})
	e.ensureSessionForTest(t, "s-sum")
	now := time.Now().UTC()
	for _, msg := range []protocol.Message{
		{ID: "m1", SessionID: "s-sum", Role: protocol.RoleUser, Content: "original task", CreatedAt: now},
		{ID: "m2", ParentID: "m1", SessionID: "s-sum", Role: protocol.RoleAssistant, ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "read_file", Arguments: map[string]any{"path": "a.go"}}}, CreatedAt: now},
		{ID: "m3", ParentID: "m2", SessionID: "s-sum", Role: protocol.RoleTool, ToolRes: &protocol.ToolResult{ToolCallID: "c1", Name: "read_file", Content: "checkpoint-data"}, CreatedAt: now},
		{ID: "m4", ParentID: "m3", SessionID: "s-sum", Role: protocol.RoleAssistant, Content: "done", CreatedAt: now},
	} {
		if err := st.AppendMessage(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
	}
	head, err := e.Compact(t.Context(), "s-sum", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(prov.reqs) != 1 {
		t.Fatalf("summary requests = %d", len(prov.reqs))
	}
	req := prov.reqs[0]
	for _, section := range []string{"## Goal", "## Completed", "## Files Modified or Read", "## Pending / Blocked"} {
		if !strings.Contains(req.System, section) {
			t.Fatalf("summary prompt missing %q", section)
		}
	}
	if req.MaxTokens != 2048 {
		t.Fatalf("summary MaxTokens = %d", req.MaxTokens)
	}
	if !strings.Contains(req.Messages[0].Content, "checkpoint-data") {
		t.Fatalf("summary input lost transcript: %s", req.Messages[0].Content)
	}
	msgs, err := st.ListBranch(t.Context(), "s-sum", head)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) == 0 || msgs[len(msgs)-1].Kind != "compaction" {
		t.Fatalf("missing compaction node: %+v", msgs)
	}
	content := msgs[len(msgs)-1].Content
	if !strings.Contains(content, "durable summary") || !strings.Contains(content, "Runtime Checkpoint") || !strings.Contains(content, "Recent files: a.go, b.go") {
		t.Fatalf("compaction content missing checkpoint: %s", content)
	}
}

func (e *Engine) ensureSessionForTest(t *testing.T, sid string) {
	t.Helper()
	if _, err := e.store.GetSession(t.Context(), sid); err == nil {
		return
	}
	if _, err := e.EnsureSession(t.Context(), sid, "test", "", ""); err != nil {
		t.Fatal(err)
	}
}

type partialCancelProvider struct{}

func (*partialCancelProvider) Name() string { return "partial" }
func (*partialCancelProvider) Stream(ctx context.Context, _ llm.Request, emit func(llm.Delta)) (llm.Response, error) {
	if emit != nil {
		emit(llm.Delta{Text: "partial answer"})
	}
	<-ctx.Done()
	return llm.Response{}, ctx.Err()
}

func TestCancellationPreservesPartialAssistantText(t *testing.T) {
	e, st := newTestEngineWithSQLite(t, t.TempDir())
	e.SetProvider("mock", "model", &partialCancelProvider{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 1)
	go func() {
		time.Sleep(30 * time.Millisecond)
		started <- struct{}{}
		cancel()
	}()
	trace, err := e.RunTurn(ctx, TurnInput{SessionID: "s-cancel-text", Prompt: "stream"}, func(ev protocol.Event) {
		if ev.Type == protocol.EventTextDelta {
			cancel()
		}
	})
	<-started
	if err == nil || trace.StopReason != "cancelled" {
		t.Fatalf("cancel result: stop=%s err=%v", trace.StopReason, err)
	}
	msgs, err := st.ListBranch(t.Context(), "s-cancel-text", "")
	if err != nil || len(msgs) < 2 {
		t.Fatalf("branch: %+v %v", msgs, err)
	}
	last := msgs[len(msgs)-1]
	if last.Role != protocol.RoleAssistant || !strings.Contains(last.Content, "partial answer") {
		t.Fatalf("partial text not preserved: %+v", last)
	}
	history, err := e.buildContextMessages(t.Context(), "s-cancel-text", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != len(msgs) {
		t.Fatalf("paired history changed: %d vs %d", len(history), len(msgs))
	}
}

func TestPrefixDigestStableAcrossModeAndDynamicPrompt(t *testing.T) {
	e, _ := newTestEngineWithSQLite(t, t.TempDir())
	e.cfg.Agent.CompactThreshold = 0
	prov := &okProvider{}
	e.SetProvider("mock", "model", prov)
	tr1, err := e.RunTurn(t.Context(), TurnInput{SessionID: "s-prefix1", Prompt: "one"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tr2, err := e.RunTurn(t.Context(), TurnInput{SessionID: "s-prefix2", Prompt: "two", ApprovalMode: "plan", SystemExtra: "dynamic extra"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tr1.PrefixDigest == "" || tr1.PrefixDigest != tr2.PrefixDigest {
		t.Fatalf("prefix digest changed across dynamic prompt: %q vs %q", tr1.PrefixDigest, tr2.PrefixDigest)
	}
}

func TestToolResultPruningPersistsAndForks(t *testing.T) {
	e, st := newTestEngineWithSQLite(t, t.TempDir())
	e.cfg.Agent.ToolResultBudgetTokens = 80
	e.ensureSessionForTest(t, "s-prune")
	now := time.Now().UTC()
	msgs := []protocol.Message{
		{ID: "u1", SessionID: "s-prune", Role: protocol.RoleUser, Content: "task", CreatedAt: now},
		{ID: "a1", ParentID: "u1", SessionID: "s-prune", Role: protocol.RoleAssistant, ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "grep", Arguments: map[string]any{"pattern": "x"}}}, CreatedAt: now},
		{ID: "t1", ParentID: "a1", SessionID: "s-prune", Role: protocol.RoleTool, ToolRes: &protocol.ToolResult{ToolCallID: "c1", Name: "grep", Content: strings.Repeat("old output ", 100)}, CreatedAt: now},
		{ID: "a2", ParentID: "t1", SessionID: "s-prune", Role: protocol.RoleAssistant, ToolCalls: []protocol.ToolCall{{ID: "c2", Name: "grep", Arguments: map[string]any{"pattern": "y"}}}, CreatedAt: now},
		{ID: "t2", ParentID: "a2", SessionID: "s-prune", Role: protocol.RoleTool, ToolRes: &protocol.ToolResult{ToolCallID: "c2", Name: "grep", Content: "fresh output"}, CreatedAt: now},
	}
	for _, m := range msgs {
		if err := st.AppendMessage(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	history, err := e.buildContextMessages(t.Context(), "s-prune", "")
	if err != nil {
		t.Fatal(err)
	}
	pruned := e.pruneToolResults(t.Context(), "s-prune", history)
	replaced := false
	for _, m := range pruned {
		if m.ID == "t1" && m.ToolRes != nil {
			replaced = strings.Contains(m.ToolRes.Content, "[old tool output omitted:")
		}
		if m.ID == "t2" && (m.ToolRes == nil || m.ToolRes.Content != "fresh output") {
			t.Fatal("recent tool result was pruned")
		}
	}
	if !replaced {
		t.Fatal("old tool result was not replaced")
	}
	items, err := st.(store.ContextReplacementStore).ListContextReplacements(t.Context(), "s-prune")
	if err != nil || len(items) != 1 || items[0].MessageID != "t1" || items[0].Reason != "tool_budget" {
		t.Fatalf("replacement records: %+v %v", items, err)
	}
	// Rebuilding context applies the persisted replacement.
	rebuilt, err := e.buildContextMessages(t.Context(), "s-prune", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range rebuilt {
		if m.ID == "t1" && (m.ToolRes == nil || !strings.Contains(m.ToolRes.Content, "[old tool output omitted:")) {
			t.Fatalf("replacement not applied on rebuild: %+v", m.ToolRes)
		}
	}
	// Fork copies replacement records with remapped message IDs.
	fork, err := e.Fork(t.Context(), "s-prune", "", "")
	if err != nil {
		t.Fatal(err)
	}
	forkItems, err := st.(store.ContextReplacementStore).ListContextReplacements(t.Context(), fork.ID)
	if err != nil || len(forkItems) != 1 || forkItems[0].MessageID == "t1" {
		t.Fatalf("fork replacement records: %+v %v", forkItems, err)
	}
	forkMsgs, err := e.buildContextMessages(t.Context(), fork.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range forkMsgs {
		if m.ToolRes != nil && strings.Contains(m.ToolRes.Content, "[old tool output omitted:") {
			found = true
		}
	}
	if !found {
		t.Fatal("fork did not apply copied replacement")
	}
}

func TestMaxToolOutputConfigLimit(t *testing.T) {
	ws := t.TempDir()
	e, _ := newTestEngineWithSQLite(t, ws)
	e.cfg.Agent.MaxToolOutputBytes = 100
	e.registry.Register(&tools.FuncTool{ToolName: "big", Risk: protocol.RiskRead, ExecuteFn: func(context.Context, map[string]any) (string, error) {
		return strings.Repeat("Z", 500), nil
	}})
	res, _ := e.ExecuteToolGate(t.Context(), "s", "t", protocol.ToolCall{ID: "c1", Name: "big"}, false, nil, nil)
	if res.SpillPath == "" || !strings.Contains(res.Content, "truncated") {
		t.Fatalf("configured spill limit not applied: %+v", res)
	}
	if _, err := os.Stat(res.SpillPath); err != nil {
		t.Fatalf("spill file missing: %v", err)
	}
}
