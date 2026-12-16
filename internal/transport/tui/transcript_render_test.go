package tui

import (
	"strings"
	"testing"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/zhimoe/mote/internal/protocol"
)

func TestConsecutiveToolsRenderAsGroup(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	m.width, m.height = 120, 30
	m.appendEntry(entry{kind: entryTool, title: "read_file", detail: "a.go", text: "package a", meta: "12ms", durationMS: 12})
	m.appendEntry(entry{kind: entryTool, title: "read_file", detail: "b.go", text: "package b", meta: "8ms", durationMS: 8})
	m.appendEntry(entry{kind: entryTool, title: "grep", detail: "foo", text: "a.go:1:foo", meta: "5ms", durationMS: 5})
	m.refreshViewport(true)

	collapsed := xansi.Strip(m.vp.GetContent())
	for _, want := range []string{"Explored 2 files, 1 search", "(a.go, b.go)", "25ms", "Ctrl+O to expand"} {
		if !strings.Contains(collapsed, want) {
			t.Fatalf("collapsed group missing %q:\n%s", want, collapsed)
		}
	}
	for _, hidden := range []string{"package a", "a.go:1:foo", "read_file"} {
		if strings.Contains(collapsed, hidden) {
			t.Fatalf("collapsed group leaked %q:\n%s", hidden, collapsed)
		}
	}

	m.toggleLatestCollapse()
	expanded := xansi.Strip(m.vp.GetContent())
	for _, want := range []string{"read_file", "a.go", "grep", "package a", "package b", "a.go:1:foo", "Ctrl+O to collapse"} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("expanded group missing %q:\n%s", want, expanded)
		}
	}

	m.toggleLatestCollapse()
	if again := xansi.Strip(m.vp.GetContent()); strings.Contains(again, "package a") {
		t.Fatalf("group did not collapse:\n%s", again)
	}
}

func TestHistoryRestoresThoughtsAndGroupedTools(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	m.width, m.height = 160, 30
	msgs := []protocol.Message{
		{ID: "u1", Role: protocol.RoleUser, Content: "inspect the code"},
		{ID: "a1", Role: protocol.RoleAssistant, Thinking: "Let me inspect main.go before editing.\nThe entry point is small.", ToolCalls: []protocol.ToolCall{
			{ID: "c1", Name: "read_file", Arguments: map[string]any{"path": "main.go"}},
			{ID: "c2", Name: "grep", Arguments: map[string]any{"pattern": "main", "path": "."}},
			{ID: "c3", Name: "run_command", Arguments: map[string]any{"command": "go test ./..."}},
		}},
		{ID: "t1", Role: protocol.RoleTool, ToolRes: &protocol.ToolResult{ToolCallID: "c1", Name: "read_file", Content: "package main", DurationMS: 10}},
		{ID: "t2", Role: protocol.RoleTool, ToolRes: &protocol.ToolResult{ToolCallID: "c2", Name: "grep", Content: "main.go:1: package main", DurationMS: 20}},
		{ID: "t3", Role: protocol.RoleTool, ToolRes: &protocol.ToolResult{ToolCallID: "c3", Name: "run_command", Content: "ok example", DurationMS: 30}},
		{ID: "a2", Role: protocol.RoleAssistant, Content: "Looks good."},
	}
	sess := protocol.Session{ID: m.sessionID, Workspace: m.rt.Config.Workspace}
	m.applySession(sess, msgs)

	content := xansi.Strip(m.vp.GetContent())
	for _, want := range []string{
		"Thought, searched for 1 pattern, read 1 file, ran 1 shell command",
		"Let me inspect main.go",
		"Explored 1 file, 1 search (main.go, main in .)",
		"Ran 1 command (go test ./...)",
		"30ms",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("history view missing %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "package main") {
		t.Fatalf("history tool output should start collapsed:\n%s", content)
	}

	m.setCollapseAll(true)
	expanded := xansi.Strip(m.vp.GetContent())
	for _, want := range []string{"package main", "main.go:1: package main", "ok example"} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("expanded history missing %q:\n%s", want, expanded)
		}
	}
}

func TestCyclePermissionModeOnlyAutoAndYolo(t *testing.T) {
	m, rt := newTestModel(t, "fixture-key")
	if got := rt.Policy.SessionMode(m.sessionID); got != "auto" {
		t.Fatalf("default session mode = %q, want auto", got)
	}
	m.cyclePermissionMode()
	if got := rt.Policy.SessionMode(m.sessionID); got != "yolo" {
		t.Fatalf("cycle 1 = %q, want yolo", got)
	}
	m.cyclePermissionMode()
	if got := rt.Policy.SessionMode(m.sessionID); got != "auto" {
		t.Fatalf("cycle 2 = %q, want auto", got)
	}
	m.handleSlash("/mode turbo")
	if got := rt.Policy.SessionMode(m.sessionID); got != "auto" {
		t.Fatalf("invalid mode changed policy to %q", got)
	}
	last := m.entries[len(m.entries)-1]
	if last.kind != entryError || !strings.Contains(last.text, "invalid permissions.mode") {
		t.Fatalf("expected invalid mode error, got %+v", last)
	}
	m.cyclePermissionMode()
	if got := rt.Policy.SessionMode(m.sessionID); got != "yolo" {
		t.Fatalf("mode after rejected invalid mode = %q, want yolo", got)
	}
}
