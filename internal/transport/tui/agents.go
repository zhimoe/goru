package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/zhimoe/goru/internal/core/runtime"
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
	case "diff", "merge", "discard":
		m.reviewAgent(action, id)
	case "send":
		if id == "" || instruction == "" {
			m.appendError("Usage: /agents send <id> <message>")
			return
		}
		if err := m.rt.SendAgent(m.ctx, m.sessionID, id, instruction, m.allowedTools()); err != nil {
			m.appendError(err.Error())
			return
		}
		m.nextCmd = m.showToast("Started follow-up for "+id, false)
	case "answer":
		if len(fields) < 4 {
			m.appendError("Usage: /agents answer <id> <question-id> <answer>")
			return
		}
		if err := m.rt.AnswerAgent(m.ctx, m.sessionID, id, fields[2], strings.Join(fields[3:], " ")); err != nil {
			m.appendError(err.Error())
			return
		}
		m.nextCmd = m.showToast("Answered "+id, false)
	case "wait":
		seconds := 30
		if len(fields) == 3 {
			n, err := strconv.Atoi(fields[2])
			if err != nil || n < 0 || n > 120 {
				m.appendError("Wait must be 0 to 120 seconds")
				return
			}
			seconds = n
		}
		if id == "" || len(fields) > 3 {
			m.appendError("Usage: /agents wait <id> [seconds]")
			return
		}
		ctx, rt, parent := m.ctx, m.rt, m.sessionID
		m.nextCmd = func() tea.Msg {
			result, err := rt.WaitAgent(ctx, parent, id, time.Duration(seconds)*time.Second)
			return agentWaitMsg{parent, result, err}
		}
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
		m.nextCmd = m.stopAgent(id)
	case "steer":
		if id == "" || instruction == "" {
			m.appendError("Usage: /agents steer <id> <instruction>")
			return
		}
		if err := m.rt.SteerAgent(m.ctx, m.sessionID, id, instruction); err != nil {
			m.appendError(err.Error())
			return
		}
		m.nextCmd = m.showToast("Steered agent "+shortID(id), false)
	default:
		m.appendError("Usage: /agents [list|report|wait|send|answer|stop|steer|diff|merge|discard]")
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
		info := m.agentInfo(sess)
		status := info.Status
		label := fmt.Sprintf("%s  %-8s  %-10s  %s", shortID(sess.ID), sess.AgentProfile, status, sessionTitle(sess.Title))
		desc := sess.UpdatedAt.Local().Format("01-02 15:04")
		items = append(items, pickerItem{label: "Report  " + label, desc: desc, value: agentAction{kind: "report", id: sess.ID}})
		if status == "running" || status == "waiting" {
			items = append(items, pickerItem{label: "Stop    " + label, desc: "cancel this child turn", value: agentAction{kind: "stop", id: sess.ID}})
		}
	}
	m.openPicker("Subagents", items, func(item pickerItem) tea.Cmd {
		action, _ := item.value.(agentAction)
		switch action.kind {
		case "report":
			m.showAgentReport(action.id)
		case "stop":
			return m.stopAgent(action.id)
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
		info := m.agentInfo(sess)
		status := info.Status
		lines = append(lines, fmt.Sprintf("  %s  %-10s  %-8s  %s", sess.ID, sess.AgentProfile, status, sessionTitle(sess.Title)))
		if info.QuestionID != "" {
			lines = append(lines, questionLines(info)...)
		}
	}
	m.appendEntry(entry{kind: entryRaw, lines: lines})
}

type agentWaitMsg struct {
	parent string
	result runtime.AgentSnapshot
	err    error
}

func questionLines(info runtime.AgentSnapshot) []string {
	return []string{boundOutput(sanitizeOutput(info.Question), 4096), fmt.Sprintf("/agents answer %s %s <answer>", info.ID, info.QuestionID)}
}

func (m *model) showAgentReport(id string) {
	info, err := m.rt.WaitAgent(m.ctx, m.sessionID, id, 0)
	m.showAgentResult(info, err)
}

func (m *model) showAgentResult(info runtime.AgentSnapshot, err error) {
	if err != nil {
		m.appendError(err.Error())
		return
	}
	lines := []string{brandStyle.Render(fmt.Sprintf("Agent %s · %s", info.ID, info.Profile)), fmt.Sprintf("status  %s", info.Status)}
	if info.TimedOut {
		lines = append(lines, "Wait timed out. Agent still running.")
	}
	if info.QuestionID != "" {
		lines = append(lines, questionLines(info)...)
	}
	if info.Report != "" {
		lines = append(lines, strings.Split(boundOutput(sanitizeOutput(info.Report), 16*1024), "\n")...)
	}
	m.appendEntry(entry{kind: entryRaw, lines: lines})
}

func (m *model) stopAgent(id string) tea.Cmd {
	stopped, err := m.rt.StopAgent(m.ctx, m.sessionID, id)
	if err != nil {
		m.appendError(err.Error())
		return nil
	}
	if !stopped {
		return m.showToast("Agent "+shortID(id)+" is not running", true)
	}
	return m.showToast("Stopped agent "+shortID(id), false)
}

func (m *model) agentInfo(sess protocol.Session) runtime.AgentSnapshot {
	info, err := m.rt.AgentSummary(m.ctx, m.sessionID, sess.ID)
	if err != nil {
		return runtime.AgentSnapshot{ID: sess.ID, Status: "unknown"}
	}
	return info
}
