package tui

import (
	"context"
	"fmt"
	"iter"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/zhimoe/aglet/internal/agent"
	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/permissions"
)

func TestApprovalFitsWindowAndScrolls(t *testing.T) {
	m := NewModel(Config{})
	m.Update(tea.WindowSizeMsg{Width: 48, Height: 14})
	var diff strings.Builder
	for i := range 100 {
		fmt.Fprintf(&diff, "+ line %03d %s\n", i, strings.Repeat("界", 40))
	}
	m.Update(approvalRequestMsg{
		req:  permissions.ApprovalRequest{ToolName: "edit_file", Diff: diff.String()},
		resp: make(chan permissions.Decision, 1),
	})
	before := m.View().Content
	if height := lipglossHeight(before); height > 14 {
		t.Fatalf("approval height = %d; viewport = %d; view = %q", height, m.vp.Height(), before)
	}
	if !strings.Contains(before, "line 000") || strings.Contains(before, "line 099") {
		t.Fatalf("unexpected initial view: %q", before)
	}
	m.scrollApproval(1000)
	after := m.View().Content
	if !strings.Contains(after, "line 099") || lipglossHeight(after) > 14 {
		t.Fatalf("unexpected scrolled view: %q", after)
	}
}

func TestRefreshPreservesScroll(t *testing.T) {
	m := NewModel(Config{ApprovalMode: config.ApprovalAutoEdit})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 12})
	m.items = append(m.items, &item{kind: itemInfo, text: strings.Repeat("history\n", 50)})
	m.refresh()
	if !m.vp.AtBottom() {
		t.Fatal("viewport stopped following")
	}
	m.vp.SetYOffset(3)
	m.applyEvent(agent.Event{Type: agent.EventTextDelta, Text: "new delta"})
	m.refresh()
	if got := m.vp.YOffset(); got != 3 {
		t.Fatalf("stream moved viewport to %d", got)
	}
}

func TestHelpIncludesCompletionAndReload(t *testing.T) {
	if !strings.Contains(strings.Join(slashUsage, "\n"), "/mcp [reload]") {
		t.Fatal("reload missing from help")
	}
	seen := map[string]bool{}
	for _, name := range commandNames() {
		if seen[name] || strings.Contains(name, " ") {
			t.Fatal(name)
		}
		seen[name] = true
	}
}

func TestFailedResumeKeepsDisplayedSession(t *testing.T) {
	m := NewModel(Config{SessionID: "original"})
	m.items = []*item{{kind: itemUser, text: "original history"}}
	m.switching = true
	m.Update(resumedMsg{id: "missing", err: fmt.Errorf("history unavailable")})
	if m.switching || m.sessionID != "original" || m.cfg.SessionID != "original" || m.items[0].text != "original history" {
		t.Fatal("failed resume changed displayed session")
	}
}

type reviewModeLLM struct {
	modes chan string
}

func (reviewModeLLM) Name() string { return "review-fixture" }

func (llm reviewModeLLM) GenerateContent(ctx context.Context, _ *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		llm.modes <- permissions.EffectiveMode(ctx, config.ApprovalAutoEdit)
		yield(&model.LLMResponse{
			Content: genai.NewContentFromText("complete", genai.RoleModel), TurnComplete: true,
		}, nil)
	}
}

func TestReviewTurnUsesReadOnlyContext(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Workspace = dir
	cfg.SessionDB = filepath.Join(dir, "sessions.db")
	cfg.ApprovalMode = config.ApprovalAutoEdit
	llm := reviewModeLLM{modes: make(chan string, 2)}
	rt, err := agent.New(t.Context(), cfg, agent.Options{ModelLLM: llm})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	m := NewModel(Config{Runtime: rt, Context: t.Context(), ApprovalMode: cfg.ApprovalMode})
	_, cmd := m.handleSlash("/review")
	drain := func(cmd tea.Cmd) {
		t.Helper()
		if cmd == nil {
			t.Fatal("missing command")
		}
		for cmd != nil {
			_, cmd = m.Update(cmd())
		}
	}
	drain(cmd)
	if m.busy || m.reviewMode || rt.ApprovalMode() != config.ApprovalAutoEdit {
		t.Fatal("review mode did not end")
	}
	drain(m.submitPrompt(queuedPrompt{text: "next turn"}))
	for _, want := range []string{config.ApprovalReadOnly, config.ApprovalAutoEdit} {
		select {
		case got := <-llm.modes:
			if got != want {
				t.Fatalf("turn mode = %q, want %q", got, want)
			}
		default:
			t.Fatal("model was not called")
		}
	}
}

func TestNewSessionClearsPreviousContextUsage(t *testing.T) {
	m := NewModel(Config{SessionID: "previous"})
	m.applyEvent(agent.Event{Type: agent.EventUsage, Usage: &agent.Usage{Prompt: 123, Total: 123}})
	m.elapsed = time.Second
	m.Update(resumedMsg{id: "new", fresh: true})
	if m.sessionID != "new" || m.usage != (agent.Usage{}) || m.latestPrompt != 0 || m.elapsed != 0 {
		t.Fatalf("new session retained prior state: usage=%+v prompt=%d elapsed=%v", m.usage, m.latestPrompt, m.elapsed)
	}
}
