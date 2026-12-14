package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zhimoe/goru/internal/protocol"
)

func TestApplySessionReconstructsTranscript(t *testing.T) {
	m, rt := newTestModel(t, "fixture-key")
	ctx := t.Context()
	sess, err := rt.NewSession(ctx, "history")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	msgs := []protocol.Message{
		{ID: "m1", SessionID: sess.ID, Role: protocol.RoleUser, Content: "read the file", CreatedAt: now},
		{ID: "m2", ParentID: "m1", SessionID: sess.ID, Role: protocol.RoleAssistant, Thinking: "need to inspect", CreatedAt: now,
			ToolCalls: []protocol.ToolCall{{ID: "c1", Name: "read_file", Arguments: map[string]any{"path": "a.txt"}}}},
		{ID: "m3", ParentID: "m2", SessionID: sess.ID, Role: protocol.RoleTool, CreatedAt: now,
			ToolRes: &protocol.ToolResult{ToolCallID: "c1", Name: "read_file", Content: "file body"}},
		{ID: "m4", ParentID: "m3", SessionID: sess.ID, Role: protocol.RoleAssistant, Content: "done", CreatedAt: now},
	}
	for _, msg := range msgs {
		if err := rt.Store.AppendMessage(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	sess.HeadEventID = "m4"
	if err := rt.Store.UpdateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}

	m.applySession(sess, msgs)
	if len(m.entries) != 4 {
		t.Fatalf("entries = %d, want 4", len(m.entries))
	}
	kinds := make([]entryKind, len(m.entries))
	for i, e := range m.entries {
		kinds[i] = e.kind
	}
	want := []entryKind{entryUser, entryThinking, entryTool, entryAssistant}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("entry %d kind = %v, want %v", i, kinds[i], want[i])
		}
	}
	if got := m.entries[2].text; !strings.Contains(got, "file body") {
		t.Fatalf("tool result = %q", got)
	}
}

func TestCmdNameNewAndResume(t *testing.T) {
	m, rt := newTestModel(t, "fixture-key")
	ctx := t.Context()
	sess, err := rt.NewSession(ctx, "original")
	if err != nil {
		t.Fatal(err)
	}
	m.sessionID = sess.ID
	m.cmdName("renamed")
	got, err := rt.Store.GetSession(ctx, sess.ID)
	if err != nil || got.Title != "renamed" {
		t.Fatalf("renamed session = %q, %v", got.Title, err)
	}

	m.cmdNew()
	if m.sessionID == sess.ID {
		t.Fatal("new session reused the old id")
	}
	newID := m.sessionID
	if len(m.entries) != 1 || m.entries[0].kind != entryNotice {
		t.Fatalf("new session entries = %+v", m.entries)
	}

	m.cmdResume(sess.ID)
	if m.sessionID != sess.ID {
		t.Fatalf("resume id = %q, want %q", m.sessionID, sess.ID)
	}
	m.cmdResume(newID)
	if m.sessionID != newID {
		t.Fatalf("second resume id = %q, want %q", m.sessionID, newID)
	}
}

func TestCmdCopyCodeAndTools(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	m.entries = append(m.entries, entry{kind: entryAssistant, text: "before\n```go\nfmt.Println(1)\n```\nafter"})
	m.cmdCopy("code")
	if m.nextCmd == nil {
		t.Fatal("copy did not schedule a clipboard command")
	}
	if got := lastCodeBlock(m.entries[0].text); got != "fmt.Println(1)" {
		t.Fatalf("code block = %q", got)
	}
	m.entries = nil
	m.cmdCopy("")
	if m.nextCmd == nil {
		t.Fatal("empty copy should schedule a toast expiry command")
	}
	if len(m.entries) != 0 {
		t.Fatalf("empty copy entered the transcript: %+v", m.entries)
	}
	if m.toast != "Nothing to copy" {
		t.Fatalf("empty copy toast = %q", m.toast)
	}

	m.cmdTools("")
	if len(m.entries) == 0 || m.entries[len(m.entries)-1].kind != entryRaw {
		t.Fatal("tools output missing")
	}
}

func TestToolsToggleSessionScope(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	m.cmdTools("-grep")
	if !m.disabledTools["grep"] {
		t.Fatal("grep not disabled")
	}
	allowed := m.allowedTools()
	if slices.Contains(allowed, "grep") || !slices.Contains(allowed, "read_file") {
		t.Fatalf("allowed tools = %v", allowed)
	}
	m.cmdTools("+grep")
	if m.disabledTools["grep"] {
		t.Fatal("grep not re-enabled")
	}
	m.cmdTools("-grep,-glob")
	if !m.disabledTools["grep"] || !m.disabledTools["glob"] {
		t.Fatal("multi-toggle failed")
	}
	m.cmdTools("reset")
	if len(m.disabledTools) != 0 {
		t.Fatalf("reset left %v", m.disabledTools)
	}
}

func TestTasksAndAgentsEmptyState(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	m.cmdTasks("")
	if len(m.entries) == 0 || !strings.Contains(m.entries[len(m.entries)-1].text, "No background jobs") {
		t.Fatalf("tasks notice missing: %+v", m.entries)
	}
	m.cmdAgents("")
	if len(m.entries) == 0 || !strings.Contains(m.entries[len(m.entries)-1].text, "No child agents") {
		t.Fatalf("agents notice missing: %+v", m.entries)
	}
}

func TestPickerFilterAndTrustStatus(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	m.openPicker("test", []pickerItem{
		{label: "one", desc: "first"},
		{label: "two", desc: "second"},
	}, nil)
	m.picker.filter = "two"
	items := m.filteredPickerItems()
	if len(items) != 1 || items[0].label != "two" {
		t.Fatalf("filtered items = %+v", items)
	}
	m.closePicker()
	m.cmdTrust("status")
	if len(m.entries) == 0 || !strings.Contains(m.entries[len(m.entries)-1].text, "Workspace") {
		t.Fatalf("trust status missing: %+v", m.entries)
	}
}

func TestAgentStatusRequiresTerminalTrace(t *testing.T) {
	m, rt := newTestModel(t, "fixture-key")
	child, err := rt.Engine.EnsureSession(t.Context(), "child", "child", m.sessionID, "general")
	if err != nil {
		t.Fatal(err)
	}
	if status := m.agentInfo(child).Status; status != "interrupted" {
		t.Fatal(status)
	}
	for _, tc := range []struct {
		reason protocol.StopReason
		want   string
	}{{"end_turn", "completed"}, {"error", "failed"}, {"cancelled", "cancelled"}, {"cost_limit", "cost_limit"}} {
		if err := rt.Store.SaveTrace(t.Context(), protocol.TurnTrace{TurnID: tc.want, SessionID: child.ID, StopReason: tc.reason}); err != nil {
			t.Fatal(err)
		}
		if got := m.agentInfo(child).Status; got != tc.want {
			t.Fatalf("status %q want %q", got, tc.want)
		}
	}
}
