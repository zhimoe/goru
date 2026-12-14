package tui

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

type reviewDiffDoneMsg struct {
	label string
	diff  string
	err   error
}

func (m *model) cmdReview(arg string) {
	if m.busy || m.asyncOp != "" {
		m.appendError("Finish or cancel the current turn before running /review")
		return
	}
	arg = strings.TrimSpace(arg)
	args := map[string]any{}
	label := "working tree"
	if strings.EqualFold(arg, "staged") {
		args["staged"] = true
		label = "staged changes"
	} else if arg != "" {
		if strings.HasPrefix(arg, "-") || strings.ContainsAny(arg, "\r\n") {
			m.appendError("invalid review path")
			return
		}
		args["path"] = arg
		label = arg
	}
	tool, ok := m.rt.Registry.Get("git_diff")
	if !ok {
		m.appendError("git_diff tool is not available")
		return
	}
	m.asyncOp = "Loading diff for " + label
	m.turnStarted = time.Now()
	baseCtx := m.ctx
	m.nextCmd = tea.Batch(m.tick(), func() tea.Msg {
		ctx, cancel := context.WithTimeout(baseCtx, 10*time.Second)
		defer cancel()
		out, err := tool.Execute(ctx, args)
		return reviewDiffDoneMsg{label: label, diff: out, err: err}
	})
}

func (m *model) handleReviewDiffDone(msg reviewDiffDoneMsg) tea.Cmd {
	m.asyncOp = ""
	if msg.err != nil {
		m.appendError(msg.err.Error())
		return nil
	}
	out := boundOutput(sanitizeOutput(msg.diff), 50*1024)
	if strings.TrimSpace(out) == "" {
		m.appendNotice("No diff to review for " + msg.label)
		return nil
	}
	m.addUserMessage("Review: " + msg.label)
	return m.startTurnWithOptions(reviewPrompt(out), turnOptions{
		ReadOnly:     true,
		ApprovalMode: "plan",
		SystemExtra:  "This is a read-only code review. Do not modify files or run mutating commands. Cite file:line and severity.",
	})
}

func reviewPrompt(diff string) string {
	return "Review the following git diff for correctness, security, and test risks.\n" +
		"Do not modify files or run mutating commands.\n" +
		"Report findings with file:line and severity (high/medium/low). If there are no findings, say so explicitly.\n\n" +
		"```diff\n" + diff + "\n```\n"
}
