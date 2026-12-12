package tui

import (
	"context"
	"strings"
	"time"
)

func (m *model) cmdReview(arg string) {
	if m.busy {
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
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
	defer cancel()
	out, err := tool.Execute(ctx, args)
	if err != nil {
		m.appendError(err.Error())
		return
	}
	out = boundOutput(sanitizeOutput(out), 50*1024)
	if strings.TrimSpace(out) == "" {
		m.appendNotice("No diff to review for " + label)
		return
	}
	m.addUserMessage("Review: " + label)
	m.nextCmd = m.startTurnWithOptions(reviewPrompt(out), turnOptions{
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
