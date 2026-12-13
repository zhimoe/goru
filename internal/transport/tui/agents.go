package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/zhimoe/goru/internal/protocol"
)

type agentAction struct {
	kind string
	id   string
}

func (m *model) cmdAgents(arg string) {
	fields := strings.Fields(arg)
	action := ""
	id := ""
	instruction := ""
	if len(fields) > 0 {
		action = strings.ToLower(fields[0])
	}
	if len(fields) > 1 {
		id = fields[1]
	}
	if len(fields) > 2 {
		instruction = strings.Join(fields[2:], " ")
	}
	switch action {
	case "", "list":
		if action == "list" {
			m.showAgents()
			return
		}
		m.pickAgents()
	case "report", "log":
		if id == "" {
			m.appendError("Usage: /agents report <id>")
			return
		}
		m.showAgentReport(id)
	case "stop", "cancel":
		if id == "" {
			m.appendError("Usage: /agents stop <id>")
			return
		}
		m.stopAgent(id)
	case "steer":
		if id == "" || instruction == "" {
			m.appendError("Usage: /agents steer <id> <instruction>")
			return
		}
		if err := m.rt.SteerAgent(m.ctx, m.sessionID, id, instruction); err != nil {
			m.appendError(err.Error())
			return
		}
		m.appendNotice("Steered agent " + shortID(id))
	default:
		m.appendError("Usage: /agents [list|report <id>|stop <id>|steer <id> <text>]")
	}
}

func (m *model) agentList() []protocol.Session {
	agents, err := m.rt.ListAgents(m.ctx, m.sessionID)
	if err != nil {
		m.appendError(err.Error())
		return nil
	}
	return agents
}

func (m *model) pickAgents() {
	agents := m.agentList()
	if len(agents) == 0 {
		m.appendNotice("No child agents for this session")
		return
	}
	items := make([]pickerItem, 0, len(agents)*2)
	for _, sess := range agents {
		status := m.agentStatus(sess.ID)
		label := fmt.Sprintf("%s  %-8s  %-10s  %s", shortID(sess.ID), sess.AgentProfile, status, sessionTitle(sess.Title))
		desc := sess.UpdatedAt.Local().Format("01-02 15:04")
		items = append(items, pickerItem{label: "Report  " + label, desc: desc, value: agentAction{kind: "report", id: sess.ID}})
		if status == "running" {
			items = append(items, pickerItem{label: "Stop    " + label, desc: "cancel this child turn", value: agentAction{kind: "stop", id: sess.ID}})
		}
	}
	m.openPicker("Subagents", items, func(item pickerItem) tea.Cmd {
		action, _ := item.value.(agentAction)
		switch action.kind {
		case "report":
			m.showAgentReport(action.id)
		case "stop":
			m.stopAgent(action.id)
		}
		return nil
	})
}

func (m *model) showAgents() {
	agents := m.agentList()
	if len(agents) == 0 {
		m.appendNotice("No child agents for this session")
		return
	}
	lines := []string{brandStyle.Render(fmt.Sprintf("Subagents · %d", len(agents)))}
	for _, sess := range agents {
		status := m.agentStatus(sess.ID)
		lines = append(lines, fmt.Sprintf("  %s  %-10s  %-8s  %s", sess.ID, sess.AgentProfile, status, sessionTitle(sess.Title)))
	}
	m.appendEntry(entry{kind: entryRaw, lines: lines})
}

func (m *model) showAgentReport(id string) {
	sess, msgs, err := m.rt.AgentReport(m.ctx, m.sessionID, id)
	if err != nil {
		m.appendError(err.Error())
		return
	}
	text := ""
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == protocol.RoleAssistant && strings.TrimSpace(msgs[i].Content) != "" {
			text = msgs[i].Content
			break
		}
	}
	status := m.agentStatus(id)
	lines := []string{
		brandStyle.Render(fmt.Sprintf("Agent %s · %s", shortID(sess.ID), sess.AgentProfile)),
		fmt.Sprintf("status  %s", status),
		fmt.Sprintf("title   %s", sessionTitle(sess.Title)),
		"",
	}
	if strings.TrimSpace(text) == "" {
		lines = append(lines, dimStyle.Render("(no assistant report yet)"))
	} else {
		lines = append(lines, strings.Split(boundOutput(sanitizeOutput(m.redact(text)), 16*1024), "\n")...)
	}
	m.appendEntry(entry{kind: entryRaw, lines: lines})
}

func (m *model) stopAgent(id string) {
	stopped, err := m.rt.StopAgent(m.ctx, m.sessionID, id)
	if err != nil {
		m.appendError(err.Error())
		return
	}
	if !stopped {
		m.appendNotice("Agent " + shortID(id) + " is not running")
		return
	}
	m.appendNotice("Stopped agent " + shortID(id))
}

// A missing terminal trace can indicate a crash. Never infer success from
// absence in the live agent registry.
func (m *model) agentStatus(id string) string {
	if m.rt.AgentRunning(id) {
		return "running"
	}
	traces, err := m.rt.Store.ListTraces(m.ctx, id, 1)
	if err != nil {
		return "unknown"
	}
	if len(traces) == 0 {
		return "interrupted"
	}
	tr := traces[0]
	switch {
	case tr.StopReason == "cancelled":
		return "cancelled"
	case tr.Error != "" || tr.StopReason == "error":
		return "failed"
	case tr.StopReason == "end_turn" || tr.StopReason == "stop" || tr.StopReason == "stop_sequence":
		return "completed"
	case tr.StopReason == "" || tr.StopReason == "lease_expired":
		return "interrupted"
	default:
		return string(tr.StopReason)
	}
}
