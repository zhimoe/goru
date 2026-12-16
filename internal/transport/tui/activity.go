package tui

import (
	"fmt"
	"strings"
)

// activityCounts summarizes the tools executed after a thinking block so the
// collapsed thought header can read like Agy: "Thought for 4s, ran 5 shell commands".
type activityCounts struct {
	searches int
	reads    int
	listings int
	shell    int
	edits    int
	other    int
	failed   int
}

func (a *activityCounts) addTool(name string) {
	switch name {
	case "grep":
		a.searches++
	case "read_file":
		a.reads++
	case "glob", "list_dir", "list_directory":
		a.listings++
	case "run_command", "bash_output", "kill_shell", "write_stdin":
		a.shell++
	case "write_file", "edit_file", "apply_patch", "delete_file", "move_file":
		a.edits++
	case "update_plan", "update_steps", "update_focus":
		// UI checklist tools are reflected by the pinned checklist, not counted as work.
	default:
		a.other++
	}
}

func (a *activityCounts) addFailure() {
	a.failed++
}

func (a activityCounts) summary() string {
	var parts []string
	add := func(n int, one, format string) {
		if n <= 0 {
			return
		}
		if n == 1 {
			parts = append(parts, one)
			return
		}
		parts = append(parts, fmt.Sprintf(format, n))
	}
	add(a.searches, "searched for 1 pattern", "searched for %d patterns")
	add(a.reads, "read 1 file", "read %d files")
	add(a.listings, "listed 1 directory", "listed %d directories")
	add(a.shell, "ran 1 shell command", "ran %d shell commands")
	add(a.edits, "edited 1 file", "edited %d files")
	add(a.other, "ran 1 other tool", "ran %d other tools")
	out := strings.Join(parts, ", ")
	if a.failed > 0 {
		if out != "" {
			out += " · "
		}
		out += fmt.Sprintf("%d failed", a.failed)
	}
	return out
}

func (m *model) noteToolActivity(name string) {
	if m.thoughtEntry < 0 || m.thoughtEntry >= len(m.entries) {
		return
	}
	e := &m.entries[m.thoughtEntry]
	if e.kind != entryThinking {
		return
	}
	e.activity.addTool(name)
	e.invalidate()
}

func (m *model) noteToolFailure() {
	if m.thoughtEntry < 0 || m.thoughtEntry >= len(m.entries) {
		return
	}
	e := &m.entries[m.thoughtEntry]
	if e.kind != entryThinking {
		return
	}
	e.activity.addFailure()
	e.invalidate()
}

func toolFocusPhrase(name string) string {
	switch name {
	case "read_file":
		return "Reading file"
	case "write_file":
		return "Writing file"
	case "edit_file", "apply_patch":
		return "Editing file"
	case "delete_file", "move_file":
		return "Updating files"
	case "glob", "list_dir", "list_directory":
		return "Listing files"
	case "grep", "tool_search":
		return "Searching code"
	case "run_command", "bash_output", "kill_shell", "write_stdin":
		return "Running command"
	case "update_plan":
		return "Updating steps"
	case "web_fetch", "web_search":
		return "Browsing web"
	case "":
		return "Working"
	}
	return "Running " + name
}
