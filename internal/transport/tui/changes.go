package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

func (m *model) cmdChanges(arg string) {
	if m.busy || m.asyncOp != "" {
		m.appendError("Wait for the active operation to finish")
		return
	}
	fields := strings.Fields(arg)
	if len(fields) == 0 {
		changes, err := m.rt.ReviewChanges(m.ctx, m.sessionID)
		if err != nil {
			m.appendError(err.Error())
			return
		}
		var out strings.Builder
		for _, sn := range changes {
			fmt.Fprintf(&out, "%s  %s\n", sn.ID, sn.Path)
		}
		m.appendNotice(sanitizeOutput(out.String()) + "Use /changes <id> to preview. Keep by default or /changes reject <id> [hunk numbers].")
		return
	}
	reject := fields[0] == "reject"
	if reject {
		fields = fields[1:]
	}
	if len(fields) == 0 || !reject && len(fields) != 1 {
		m.appendError("Usage: /changes [reject] <id> [hunk numbers]")
		return
	}
	var hunks []int
	for _, text := range fields[1:] {
		n, err := strconv.Atoi(text)
		if err != nil {
			m.appendError("Expected a hunk number")
			return
		}
		hunks = append(hunks, n)
	}
	out, err := m.rt.ReviewChange(m.ctx, m.sessionID, fields[0], reject, hunks)
	if err != nil {
		m.appendError(err.Error())
		return
	}
	m.appendNotice(boundOutput(sanitizeOutput(m.redact(out)), 32768))
}

func (m *model) reviewAgent(action, id string) {
	sid := m.sessionID
	preview, key, err := m.rt.AgentChanges(m.ctx, sid, id)
	if err != nil {
		m.appendError(err.Error())
		return
	}
	m.appendNotice(boundOutput(sanitizeOutput(preview), 32768))
	if action == "diff" {
		return
	}
	m.openPicker(action+" worktree "+shortID(id)+"?", []pickerItem{{label: "Cancel"}, {label: action, value: true}}, func(item pickerItem) tea.Cmd {
		if item.value != true || sid != m.sessionID {
			return nil
		}
		if err := m.rt.ResolveAgent(m.ctx, sid, id, key, action == "merge"); err != nil {
			m.appendError(err.Error())
		} else {
			m.appendNotice("Worktree resolved")
		}
		return nil
	})
}
