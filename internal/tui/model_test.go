package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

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

func TestRefreshPreservesScrollAndReviewRestoresMode(t *testing.T) {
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
	m.reviewMode = true
	m.Update(eventMsg{ev: agent.Event{Type: agent.EventDone}})
	if m.reviewMode || m.approvalMode != config.ApprovalAutoEdit {
		t.Fatal("review left the viewport in read-only mode")
	}
	m.reviewMode = true
	m.cancelRun()
	if m.reviewMode || m.approvalMode != config.ApprovalAutoEdit {
		t.Fatal("canceled review left the viewport in read-only mode")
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
