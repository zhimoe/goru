package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/security"
)

func (m *model) cmdTasks(arg string) {
	if m.rt.Shells == nil {
		m.appendError("Shell task manager is not available")
		return
	}
	fields := strings.Fields(arg)
	action := ""
	id := ""
	command := ""
	if len(fields) > 0 {
		action = strings.ToLower(fields[0])
	}
	if len(fields) > 1 {
		id = fields[1]
		command = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(arg), fields[0]))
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
		if len(fields) == 3 {
			page, err := strconv.Atoi(fields[2])
			if err != nil || page < 1 || page > 128 {
				m.appendError("Expected page 1–128")
				return
			}
			m.showTaskPage(id, page)
		} else {
			m.showTaskLog(id)
		}
	case "stop", "kill":
		if id == "" {
			m.appendError("Usage: /tasks stop <job-id>")
			return
		}
		m.nextCmd = m.stopTask(id)
	case "send", "eof":
		if id == "" || action == "send" && len(fields) < 3 {
			m.appendError("Usage: /tasks send <id> <line> or /tasks eof <id>")
			return
		}
		text := ""
		if action == "send" {
			text = strings.TrimSpace(strings.TrimPrefix(command, id)) + "\n"
		}
		sid := m.sessionID
		send := func() tea.Cmd {
			if sid != m.sessionID {
				return nil
			}
			if err := m.rt.Shells.WriteInput(m.ctx, sid, id, text, action == "eof"); err != nil {
				m.appendError(err.Error())
				return nil
			}
			return m.showToast("Input sent", false)
		}
		decision, reason := m.rt.Policy.Evaluate(sid, "write_stdin", protocol.RiskExec, map[string]any{"job_id": id, "text": text, "eof": action == "eof"})
		switch decision {
		case security.DecisionDeny:
			m.appendError(reason)
		case security.DecisionAsk:
			m.openPicker("Send terminal input?", []pickerItem{{label: "Cancel"}, {label: "Send", desc: reason, value: true}}, func(item pickerItem) tea.Cmd {
				if item.value == true {
					return send()
				}
				return nil
			})
		default:
			m.nextCmd = send()
		}
	case "run", "tty":
		if command == "" {
			m.appendError("Usage: /tasks run <command>")
			return
		}
		m.nextCmd = m.runTaskCommand(command, action == "tty")
	default:
		m.appendError("Usage: /tasks [list|log <id> [page]|stop <id>|run <command>|tty <command>|send <id> <line>|eof <id>]")
	}
}

func (m *model) runTaskCommand(command string, tty bool) tea.Cmd {
	decision, reason := m.rt.Policy.Evaluate(m.sessionID, "run_command", protocol.RiskExec, map[string]any{"command": command})
	switch decision {
	case security.DecisionDeny:
		m.appendError("Blocked: " + reason)
		return nil
	case security.DecisionAsk:
		m.openPicker("Run background command?", []pickerItem{
			{label: "Run", desc: reason + " · " + truncateCells(command, 60), value: true},
			{label: "Cancel", desc: "Do not start this job", value: false},
		}, func(item pickerItem) tea.Cmd {
			ok, _ := item.value.(bool)
			if ok {
				return m.executeTaskCommand(command, tty)
			}
			return nil
		})
		return nil
	}
	return m.executeTaskCommand(command, tty)
}

func (m *model) executeTaskCommand(command string, tty bool) tea.Cmd {
	out, err := m.rt.StartTerminal(m.ctx, m.sessionID, command, true, tty)
	if err != nil {
		m.appendError(err.Error())
		return nil
	}
	m.pollTasks()
	return m.showToast(strings.TrimSpace(out), false)
}

// taskJob keeps the TUI independent of the coding tool package: the
// transport consumes runtime shell snapshots through a local view type.
type taskJob struct {
	ID         string
	Command    string
	Status     string
	StartedAt  time.Time
	FinishedAt time.Time
}

func (m *model) taskJobs() []taskJob {
	if m.rt.Shells == nil {
		return nil
	}
	raw := m.rt.Shells.ListJobs(m.sessionID)
	jobs := make([]taskJob, len(raw))
	for i, job := range raw {
		jobs[i] = taskJob{
			ID:         job.ID,
			Command:    job.Command,
			Status:     job.Status,
			StartedAt:  job.StartedAt,
			FinishedAt: job.FinishedAt,
		}
	}
	return jobs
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
			return m.stopTask(action.id)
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
		lines = append(lines, fmt.Sprintf("  %s  %-9s  %s", job.ID, job.Status, truncateCells(oneLine(m.redact(job.Command)), 80)))
	}
	m.appendEntry(entry{kind: entryRaw, lines: lines})
}

func (m *model) pollTasks() {
	m.taskCheck = time.Now()
	if m.rt == nil || m.rt.Shells == nil {
		return
	}
	running := make(map[string]bool)
	for _, job := range m.taskJobs() {
		if job.Status == "running" {
			running[job.ID] = true
		} else if m.watchedTasks[job.ID] {
			m.appendNotice("Task " + shortID(job.ID) + " · " + job.Status)
		}
	}
	m.watchedTasks = running
}

func (m *model) showTaskLog(id string) { m.showTaskPage(id, 0) }
func (m *model) showTaskPage(id string, page int) {
	out, info, err := m.rt.Shells.JobOutput(m.sessionID, id)
	if err != nil {
		m.appendError(err.Error())
		return
	}
	out = sanitizeOutput(m.redact(out))
	const size = 16 << 10
	if page > 0 {
		start := min((page-1)*size, len(out))
		out = strings.ToValidUTF8(out[start:min(start+size, len(out))], "")
	} else if len(out) > size {
		out = "…\n" + strings.ToValidUTF8(out[len(out)-size:], "")
	}
	lines := []string{
		brandStyle.Render("Task " + shortID(id)),
		fmt.Sprintf("status  %s", info.Status),
		fmt.Sprintf("command %s", truncateCells(oneLine(m.redact(info.Command)), m.contentWidth()-10)),
		"",
	}
	lines = append(lines, strings.Split(strings.TrimRight(out, "\n"), "\n")...)
	m.appendEntry(entry{kind: entryRaw, lines: lines})
}

func (m *model) stopTask(id string) tea.Cmd {
	if err := m.rt.Shells.KillJob(m.sessionID, id); err != nil {
		m.appendError(err.Error())
		return nil
	}
	return m.showToast("Stopped task "+shortID(id), false)
}
