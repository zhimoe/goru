package tui

import (
	"testing"

	"github.com/zhimoe/mote/internal/protocol"
)

func TestSessionSettingsSurviveSwitch(t *testing.T) {
	m, rt := newTestModel(t, "fixture-key")
	first := m.sessionID
	m.cmdTools("-grep")
	m.enterPlanMode()
	m.handlePlanUpdate([]protocol.PlanItem{{ID: "1", Title: "inspect", Status: "in_progress"}})
	m.plan.turn = true
	m.plan.draft = "persisted draft"
	m.savePlanState()

	m.cmdNew()
	if len(m.disabledTools) != 0 {
		t.Fatalf("new session inherited disabled tools: %v", m.disabledTools)
	}
	if m.inPlanMode() || m.plan != nil {
		t.Fatalf("new session inherited plan state: %+v", m.plan)
	}

	m.cmdResume(first)
	if !m.disabledTools["grep"] {
		t.Fatalf("resumed disabled tools = %v", m.disabledTools)
	}
	if !m.inPlanMode() || m.plan.prevMode != "auto" {
		t.Fatalf("resumed plan state = %+v", m.plan)
	}
	if m.plan.draft != "persisted draft" || len(m.plan.items) != 1 || m.plan.items[0].Title != "inspect" {
		t.Fatalf("resumed plan content = %+v", m.plan)
	}

	m.exitPlanMode()
	if got := rt.Policy.SessionMode(first); got != "auto" {
		t.Fatalf("mode after exit = %q", got)
	}
	m.cmdNew()
	m.cmdResume(first)
	if m.inPlanMode() || m.plan == nil || m.plan.draft != "persisted draft" || len(m.plan.items) != 1 {
		t.Fatalf("resumed inactive plan = %+v", m.plan)
	}
	if !m.disabledTools["grep"] {
		t.Fatalf("disabled tools lost after mode change: %v", m.disabledTools)
	}
}
