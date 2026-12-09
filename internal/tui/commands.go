package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/zhimoe/aglet/internal/agent"
	"github.com/zhimoe/aglet/internal/commands"
	"github.com/zhimoe/aglet/internal/config"
)

func (m *Model) handleSlash(text string) (tea.Model, tea.Cmd) {
	text = strings.TrimSpace(text)
	command, args, _ := strings.Cut(text, " ")
	args = strings.TrimSpace(args)
	switch command {
	case "/quit", "/exit":
		m.denyAll()
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Quit
	case "/clear":
		m.items = nil
		m.images = nil
		m.planSteps = nil
		m.usage = agent.Usage{}
		m.refresh()
		return m, nil
	case "/help":
		m.items = append(m.items, &item{kind: itemInfo, text: `/help  /clear  /quit
/sessions  /resume <id>  /new
/skills  /agents  /commands  /status  /permissions  /mode <name>
/plan [task]  /mcp  /diff  /review  /model [name]  /tools  /image <path>
Tab completes commands and paths. ↑/↓ recalls input. Enter while busy queues a prompt.
/name args runs a custom command from .aglet/commands.
!command runs a shell command; Enter sends; Ctrl+J newline; Esc cancels.`})
		m.refresh()
		return m, nil
	case "/sessions":
		m.items = append(m.items, &item{kind: itemInfo, text: "loading sessions..."})
		m.refresh()
		return m, loadSessionsCmd(m.cfg.Runtime)
	case "/resume":
		if m.busy {
			m.items = append(m.items, &item{kind: itemInfo, text: "cancel the current run before switching sessions"})
			m.refresh()
			return m, nil
		}
		if args == "" {
			m.items = append(m.items, &item{kind: itemInfo, text: "usage: /resume <session-id>"})
			m.refresh()
			return m, nil
		}
		m.items = append(m.items, &item{kind: itemInfo, text: "resuming " + args + "..."})
		m.refresh()
		m.switching = true
		return m, resumeSessionCmd(m.cfg.Runtime, args)
	case "/new":
		if m.busy {
			m.items = append(m.items, &item{kind: itemInfo, text: "cancel the current run before creating a session"})
			m.refresh()
			return m, nil
		}
		m.items = append(m.items, &item{kind: itemInfo, text: "creating new session..."})
		m.refresh()
		m.switching = true
		return m, newSessionCmd(m.cfg.Runtime)
	case "/skills":
		list := m.cfg.Runtime.Skills()
		if len(list) == 0 {
			m.items = append(m.items, &item{kind: itemInfo, text: "no skills discovered"})
		} else {
			var b strings.Builder
			b.WriteString("Skills:\n")
			for _, s := range list {
				fmt.Fprintf(&b, "  %s — %s\n", s.Name, s.Description)
			}
			m.items = append(m.items, &item{kind: itemInfo, text: strings.TrimRight(b.String(), "\n")})
		}
		m.refresh()
		return m, nil
	case "/agents":
		list := m.cfg.Runtime.Subagents()
		if len(list) == 0 {
			m.items = append(m.items, &item{kind: itemInfo, text: "no subagents"})
		} else {
			var b strings.Builder
			b.WriteString("Subagents:\n")
			for _, def := range list {
				tools := "all tools"
				if len(def.Tools) > 0 {
					tools = strings.Join(def.Tools, ", ")
				}
				fmt.Fprintf(&b, "  %s — %s (tools: %s)\n", def.Name, def.Description, tools)
			}
			b.WriteString("The model invokes these through the task tool.")
			m.items = append(m.items, &item{kind: itemInfo, text: b.String()})
		}
		m.refresh()
		return m, nil
	case "/commands":
		list := m.cfg.Runtime.Commands()
		if len(list) == 0 {
			m.items = append(m.items, &item{kind: itemInfo, text: "no custom commands (add .aglet/commands/*.md)"})
		} else {
			var b strings.Builder
			b.WriteString("Commands:\n")
			for _, cmd := range list {
				hint := ""
				if cmd.ArgumentHint != "" {
					hint = " " + cmd.ArgumentHint
				}
				fmt.Fprintf(&b, "  /%s%s — %s\n", cmd.Name, hint, cmd.Description)
			}
			m.items = append(m.items, &item{kind: itemInfo, text: strings.TrimRight(b.String(), "\n")})
		}
		m.refresh()
		return m, nil
	case "/status":
		m.items = append(m.items, &item{kind: itemInfo, text: fmt.Sprintf(
			"profile: %s\nmodel: %s\nsession: %s\napproval mode: %s\ntokens: %d/%d/%d\nworkspace: %s",
			m.cfg.Profile, m.cfg.ModelName, m.sessionID, m.approvalMode,
			m.usage.Prompt, m.usage.Completion, m.usage.Total, m.cfg.Workspace)})
		m.refresh()
		return m, nil
	case "/permissions":
		if args == "reset" || strings.HasPrefix(args, "reset ") {
			if m.busy {
				return m, nil
			}
			m.cfg.Runtime.RevokeApprovals(strings.TrimSpace(strings.TrimPrefix(args, "reset")))
			m.items = append(m.items, &item{kind: itemInfo, text: "session approvals cleared"})
		} else {
			m.items = append(m.items, &item{kind: itemInfo, text: "approval mode: " + m.approvalMode +
				"\nuse /mode ask|read-only|auto-edit|full-auto or /permissions reset [tool]"})
		}
		m.refresh()
		return m, nil
	case "/mode":
		if m.busy {
			m.items = append(m.items, &item{kind: itemInfo, text: "cancel the current run before changing approval mode"})
			m.refresh()
			return m, nil
		}
		if args == "" {
			m.items = append(m.items, &item{kind: itemInfo, text: "approval mode: " + m.approvalMode})
			m.refresh()
			return m, nil
		}
		mode := config.NormalizeApprovalMode(args)
		switch mode {
		case config.ApprovalAsk, config.ApprovalReadOnly, config.ApprovalAutoEdit, config.ApprovalFullAuto:
			m.approvalMode = mode
			m.cfg.Runtime.SetApprovalMode(mode)
			m.items = append(m.items, &item{kind: itemInfo, text: "approval mode: " + mode})
		default:
			m.items = append(m.items, &item{kind: itemError, text: "invalid mode: " + args})
		}
		m.refresh()
		return m, nil
	case "/plan":
		if m.busy {
			m.items = append(m.items, &item{kind: itemInfo, text: "cancel the current run before entering plan mode"})
			m.refresh()
			return m, nil
		}
		m.approvalMode = config.ApprovalReadOnly
		m.cfg.Runtime.SetApprovalMode(config.ApprovalReadOnly)
		if args == "" {
			m.items = append(m.items, &item{kind: itemInfo, text: "plan mode: read-only. Describe a task, or use /plan <task>."})
			m.refresh()
			return m, nil
		}
		prompt := "Create a plan for the following task. Use update_plan and do not edit files.\n\n" + args
		m.items = append(m.items, &item{kind: itemUser, text: "/plan " + args})
		m.busy = true
		m.markNotStreaming()
		m.refresh()
		return m, m.startRun(prompt)
	case "/mcp":
		if args == "reload" && !m.busy && !m.switching && m.cfg.MCPConfig != nil {
			m.switching = true
			return m, reloadMCPCmd(m.cfg)
		}
		list := m.cfg.Runtime.MCPTools()
		if len(list) == 0 {
			m.items = append(m.items, &item{kind: itemInfo, text: "no MCP tools"})
		} else {
			m.items = append(m.items, &item{kind: itemInfo, text: "MCP tools:\n  " + strings.Join(list, "\n  ")})
		}
		m.refresh()
		return m, nil
	case "/image":
		if args == "" {
			m.items = append(m.items, &item{kind: itemInfo, text: "usage: /image <path>"})
		} else if args == "--clear" {
			m.images = nil
			m.items = append(m.items, &item{kind: itemInfo, text: "image attachments cleared"})
		} else if len(m.images) >= agent.MaxImagesPerTurn {
			m.items = append(m.items, &item{kind: itemError, text: "too many images attached"})
		} else {
			path := config.ExpandPath(args)
			if !filepath.IsAbs(path) {
				path = filepath.Join(m.cfg.Workspace, path)
			}
			image, err := agent.LoadImage(path)
			if err != nil {
				m.items = append(m.items, &item{kind: itemError, text: err.Error()})
			} else {
				m.images = append(m.images, image)
				m.items = append(m.items, &item{kind: itemInfo, text: "attached " + image.InlineData.DisplayName})
			}
		}
		m.refresh()
		return m, nil
	case "/tools":
		m.collapsedTools = !m.collapsedTools
		m.refresh()
		return m, nil
	case "/diff":
		return m, gitDiffCmd(m.cfg.Workspace)
	case "/review":
		if m.busy {
			return m, nil
		}
		m.reviewMode = true
		prompt := "Review the current uncommitted changes with git_diff. Report correctness issues, risks, and missing tests. Do not edit files."
		m.items = append(m.items, &item{kind: itemUser, text: "/review"})
		m.busy = true
		m.markNotStreaming()
		m.refresh()
		return m, m.startRun(prompt)
	case "/model":
		if args != "" {
			if m.busy {
				return m, nil
			}
			if err := m.cfg.Runtime.SetModel(args); err != nil {
				m.items = append(m.items, &item{kind: itemError, text: err.Error()})
				m.refresh()
				return m, nil
			}
			m.cfg.ModelName = m.cfg.Runtime.ModelName()
		}
		m.items = append(m.items, &item{kind: itemInfo, text: "profile: " + m.cfg.Profile + "\nmodel: " + m.cfg.ModelName + "\nuse /model <name> to switch"})
		m.refresh()
		return m, nil
	default:
		if cmd, ok := commands.Find(m.cfg.Runtime.Commands(), strings.TrimPrefix(command, "/")); ok {
			if m.busy {
				m.items = append(m.items, &item{kind: itemInfo, text: "cancel the current run before running a command"})
				m.refresh()
				return m, nil
			}
			expanded := commands.Expand(cmd, args)
			m.items = append(m.items, &item{kind: itemUser, text: text})
			m.busy = true
			m.markNotStreaming()
			m.refresh()
			return m, m.startRun(expanded)
		}
		m.items = append(m.items, &item{kind: itemInfo, text: "unknown command: " + text})
		m.refresh()
		return m, nil
	}
}
