package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/zhimoe/goru/internal/tools/coding"
)

func (m *model) cmdTasks(arg string) {
	if m.rt.Shells == nil {
		m.appendError("Shell task manager is not available")
		return
	}
	fields := strings.Fields(arg)
	action := ""
	id := ""
	if len(fields) > 0 {
		action = strings.ToLower(fields[0])
	}
	if len(fields) > 1 {
		id = fields[1]
	}
	switch action {
	case "", "list":
		if action == "list" {
			m.showTasks()
			return
		}
		m.pickTasks()
	case "log":
		if id == "" {
			m.appendError("Usage: /tasks log <job-id>")
			return
		}
		m.showTaskLog(id)
	case "stop", "kill":
		if id == "" {
			m.appendError("Usage: /tasks stop <job-id>")
			return
		}
		m.stopTask(id)
	default:
		m.appendError("Usage: /tasks [list|log <id>|stop <id>]")
	}
}

func (m *model) taskJobs() []coding.JobInfo {
	if m.rt.Shells == nil {
		return nil
	}
	return m.rt.Shells.ListJobs(m.sessionID)
}

func (m *model) redact(text string) string {
	if m.rt.Redactor == nil {
		return text
	}
	out, _ := m.rt.Redactor.RedactString(text)
	return out
}

func (m *model) pickTasks() {
	jobs := m.taskJobs()
	if len(jobs) == 0 {
		m.appendNotice("No background jobs for this session")
		return
	}
	items := make([]pickerItem, 0, len(jobs)*2)
	for _, job := range jobs {
		command := truncateCells(oneLine(m.redact(job.Command)), 70)
		label := fmt.Sprintf("%s  %-9s  %s", shortID(job.ID), job.Status, command)
		desc := job.StartedAt.Local().Format("15:04:05")
		if !job.FinishedAt.IsZero() {
			desc += " · " + formatDuration(job.FinishedAt.Sub(job.StartedAt))
		}
		items = append(items, pickerItem{label: "View  " + label, desc: desc, value: taskAction{kind: "log", id: job.ID}})
		if job.Status == "running" {
			items = append(items, pickerItem{label: "Stop  " + label, desc: "terminate this job", value: taskAction{kind: "stop", id: job.ID}})
		}
	}
	m.openPicker("Background tasks", items, func(item pickerItem) tea.Cmd {
		action, _ := item.value.(taskAction)
		switch action.kind {
		case "log":
			m.showTaskLog(action.id)
		case "stop":
			m.stopTask(action.id)
		}
		return nil
	})
}

type taskAction struct {
	kind string
	id   string
}

func (m *model) showTasks() {
	jobs := m.taskJobs()
	if len(jobs) == 0 {
		m.appendNotice("No background jobs for this session")
		return
	}
	lines := []string{brandStyle.Render(fmt.Sprintf("Tasks · %d", len(jobs)))}
	for _, job := range jobs {
		lines = append(lines, fmt.Sprintf("  %s  %-9s  %s", shortID(job.ID), job.Status, truncateCells(oneLine(m.redact(job.Command)), 80)))
	}
	m.appendEntry(entry{kind: entryRaw, lines: lines})
}

func (m *model) showTaskLog(id string) {
	out, info, err := m.rt.Shells.JobOutput(m.sessionID, id)
	if err != nil {
		m.appendError(err.Error())
		return
	}
	out = boundOutput(sanitizeOutput(m.redact(out)), 16*1024)
	lines := []string{
		brandStyle.Render("Task " + shortID(id)),
		fmt.Sprintf("status  %s", info.Status),
		fmt.Sprintf("command %s", truncateCells(oneLine(m.redact(info.Command)), m.contentWidth()-10)),
		"",
	}
	lines = append(lines, strings.Split(strings.TrimRight(out, "\n"), "\n")...)
	m.appendEntry(entry{kind: entryRaw, lines: lines})
}

func (m *model) stopTask(id string) {
	if err := m.rt.Shells.KillJob(m.sessionID, id); err != nil {
		m.appendError(err.Error())
		return
	}
	m.appendNotice("Stopped task " + shortID(id))
}
