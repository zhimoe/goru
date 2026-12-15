package tui

import (
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/protocol"
)

func TestPlanModeGuards(t *testing.T) {
	m, rt := newTestModel(t, "fixture-key")
	m.cmdPlan("")
	if !m.inPlanMode() {
		t.Fatal("plan mode not active")
	}
	if got := rt.Policy.SessionMode(m.sessionID); got != "plan" {
		t.Fatalf("session mode = %q, want plan", got)
	}
	m.cmdRewind("")
	if len(m.entries) == 0 || !strings.Contains(m.entries[len(m.entries)-1].text, "read-only") {
		t.Fatalf("rewind guard missing: %+v", m.entries)
	}
	m.handleSlash("/mode yolo")
	if len(m.entries) == 0 || !strings.Contains(m.entries[len(m.entries)-1].text, "read-only") {
		t.Fatalf("mode guard missing: %+v", m.entries)
	}
	m.cmdPlan("off")
	if m.inPlanMode() {
		t.Fatal("plan mode still active")
	}
	if got := rt.Policy.SessionMode(m.sessionID); got != "ask" {
		t.Fatalf("restored mode = %q, want ask", got)
	}
}

func TestPlanUpdateReusesEntry(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	m.enterPlanMode()
	items := []protocol.PlanItem{{ID: "1", Title: "inspect", Status: "in_progress"}}
	m.handlePlanUpdate(items)
	m.handlePlanUpdate([]protocol.PlanItem{{ID: "1", Title: "inspect", Status: "completed"}})
	if m.plan == nil || m.plan.entry < 0 || m.plan.entry >= len(m.entries) {
		t.Fatalf("plan entry = %+v", m.plan)
	}
	joined := strings.Join(m.entries[m.plan.entry].lines, "\n")
	if !strings.Contains(joined, "[x]") || !strings.Contains(joined, "inspect") {
		t.Fatalf("plan lines = %q", joined)
	}
}

func TestResumePlanGuardsAndToolSelection(t *testing.T) {
	m, rt := newTestModel(t, "fixture-key")
	s, err := rt.NewSession(t.Context(), "plan")
	if err != nil {
		t.Fatal(err)
	}
	m.applySession(s, nil)
	m.cmdTools("-grep")
	m.enterPlanMode()
	m.cmdNew()
	if m.disabledTools["grep"] || m.inPlanMode() {
		t.Fatal("new session inherited prior settings")
	}
	m.cmdResume(s.ID)
	if !m.inPlanMode() || !m.disabledTools["grep"] {
		t.Fatalf("lost plan or tools on resume: %v %v", m.plan, m.disabledTools)
	}
	m.handleSlash("/mode yolo")
	if rt.Policy.SessionMode(s.ID) != "plan" {
		t.Fatal("resumed plan was writable")
	}
	m.cmdPlan("off")
	if rt.Policy.SessionMode(s.ID) != "ask" {
		t.Fatal("expected safe fallback")
	}
}

func TestForkPlanAndTools(t *testing.T) {
	m, rt := newTestModel(t, "fixture-key")
	m.cmdNew()
	parent := m.sessionID
	m.cmdTools("-grep")
	m.handleSlash("/mode plan")
	m.handleSlash("/fork branch")
	if parent == m.sessionID || !m.inPlanMode() || rt.Policy.SessionMode(m.sessionID) != "plan" || !m.disabledTools["grep"] {
		t.Fatal("fork lost plan or tool restrictions")
	}
	m.cmdTools("+grep")
	m.cmdResume(parent)
	if !m.disabledTools["grep"] {
		t.Fatal("fork changed parent tools")
	}
}
