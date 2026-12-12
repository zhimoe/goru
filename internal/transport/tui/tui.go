package tui

import (
	"cmp"
	"context"
	"fmt"

	"strings"
	"uuid"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/protocol"
)

type eventMsg protocol.Event
type turnDoneMsg struct {
	trace protocol.TurnTrace
	err   error
}
type approvalPromptMsg struct {
	req   protocol.ApprovalRequest
	reply chan protocol.ApprovalDecision
}
type askPromptMsg struct {
	req   protocol.AskRequest
	reply chan protocol.AskResponse
}

type model struct {
	ctx       context.Context
	rt        *runtime.Runtime
	sessionID string
	width     int
	height    int

	vp        viewport.Model
	input     textinput.Model
	lines     []string
	streamBuf strings.Builder
	thinkBuf  strings.Builder
	busy      bool
	usage     protocol.Usage

	queue           []tea.Msg
	shellCancel     context.CancelFunc
	pendingApproval *approvalPromptMsg
	pendingAsk      *askPromptMsg

	evCh chan tea.Msg
}

var (
	headerStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39")).Padding(0, 1)
	userStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81"))
	thinkStyle  = lipgloss.NewStyle().Italic(true).Foreground(lipgloss.Color("244"))
	toolStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	errStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("196"))
	statusStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Padding(0, 1)
	modalStyle  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("214")).Padding(1, 2)
)

// Run launches the interactive Bubble Tea v2 Terminal Coding TUI.
func Run(ctx context.Context, rt *runtime.Runtime, sessionID string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if sessionID == "" {
		sessionID = uuid.New().String()
	}
	_, _ = rt.Engine.EnsureSession(ctx, sessionID, "CLI Session", "", "")

	ti := textinput.New()
	ti.Placeholder = "Ask Goru to code, /help, /model, /mode, /audit, or !shell..."
	ti.Focus()
	ti.CharLimit = 8192

	vp := viewport.New()
	m := &model{
		ctx:       ctx,
		rt:        rt,
		sessionID: sessionID,
		vp:        vp,
		input:     ti,
		evCh:      make(chan tea.Msg, 256),
	}
	m.appendSystem("Welcome to Goru v2 Terminal Coding TUI. Type /help for commands, !cmd for shell, Ctrl+C to quit.")

	p := tea.NewProgram(m)
	_, err := p.Run()
	return err
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, waitEvent(m.ctx, m.evCh))
}

func waitEvent(ctx context.Context, ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		select {
		case v := <-ch:
			return v
		case <-ctx.Done():
			return nil
		}
	}
}

func (m *model) appendLine(s string) {
	m.lines = append(m.lines, s)
	m.refreshViewport()
}

func (m *model) appendSystem(s string) {
	m.appendLine(thinkStyle.Render("• " + s))
}

func (m *model) refreshViewport() {
	var b strings.Builder
	for _, l := range m.lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	if m.thinkBuf.Len() > 0 && m.rt.Config.ShowThoughts {
		b.WriteString(thinkStyle.Render("thinking: " + m.thinkBuf.String()))
		b.WriteByte('\n')
	}
	if m.streamBuf.Len() > 0 {
		b.WriteString(m.streamBuf.String())
		b.WriteByte('\n')
	}
	m.vp.SetContent(b.String())
	m.vp.GotoBottom()
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.vp.SetWidth(max(20, msg.Width-2))
		m.vp.SetHeight(max(5, msg.Height-6))
		m.input.SetWidth(max(20, msg.Width-6))
		m.refreshViewport()
		return m, nil

	case approvalPromptMsg, askPromptMsg:
		m.queue = append(m.queue, msg)
		m.nextPrompt()
		return m, waitEvent(m.ctx, m.evCh)
	case shellDone:
		m.shellCancel = nil
		m.appendLine(string(msg))
		return m, nil
	case eventMsg:
		ev := protocol.Event(msg)
		switch ev.Type {
		case protocol.EventThinkingDelta:
			if s, ok := ev.Payload["text"].(string); ok {
				m.thinkBuf.WriteString(s)
				m.refreshViewport()
			}
		case protocol.EventTextDelta:
			if s, ok := ev.Payload["text"].(string); ok {
				m.streamBuf.WriteString(s)
				m.refreshViewport()
			}
		case protocol.EventToolCallStart:
			m.flushStream()
			m.appendLine(toolStyle.Render(fmt.Sprintf("▶ %v %s", ev.Payload["tool_name"], protocol.MarshalJSONString(ev.Payload["args"]))))
		case protocol.EventToolCallResult:
			status := "✓"
			if isErr, _ := ev.Payload["is_error"].(bool); isErr {
				status = "✗"
			}
			content, _ := ev.Payload["content"].(string)
			if len(content) > 300 {
				content = content[:300] + "..."
			}
			m.appendLine(thinkStyle.Render(fmt.Sprintf("  %s %v (%vms): %s", status, ev.Payload["tool_name"], ev.Payload["duration_ms"], strings.ReplaceAll(content, "\n", " "))))
		case protocol.EventUsage:
			if in, ok := ev.Payload["input_tokens"].(int); ok {
				m.usage.InputTokens += in
			}
			if out, ok := ev.Payload["output_tokens"].(int); ok {
				m.usage.OutputTokens += out
			}
			if cost, ok := ev.Payload["cost_usd"].(float64); ok {
				m.usage.CostUSD += cost
			}
		case protocol.EventError:
			m.flushStream()
			m.appendLine(errStyle.Render(fmt.Sprintf("Error: %v", ev.Payload["error"])))
		}
		return m, waitEvent(m.ctx, m.evCh)

	case turnDoneMsg:
		m.queue = nil
		m.pendingAsk = nil
		m.pendingApproval = nil
		m.busy = false
		m.flushStream()
		if msg.err != nil {
			m.appendLine(errStyle.Render("Turn failed: " + msg.err.Error()))
		}
		return m, waitEvent(m.ctx, m.evCh)

	case tea.KeyPressMsg:
		key := msg.String()
		if m.shellCancel != nil {
			if key == "ctrl+c" || key == "esc" {
				m.shellCancel()
			}
			return m, nil
		}
		if m.pendingApproval != nil && key != "ctrl+c" {
			switch strings.ToLower(key) {
			case "y":
				m.pendingApproval.reply <- protocol.ApprovalDecision{Approved: true}
				m.pendingApproval = nil
				m.nextPrompt()
				m.appendSystem("Approved tool execution")
			case "a":
				m.pendingApproval.reply <- protocol.ApprovalDecision{Approved: true, AlwaysAllow: true}
				m.pendingApproval = nil
				m.nextPrompt()
				m.appendSystem("Approved (identical arguments this session)")
			case "n", "esc":
				m.pendingApproval.reply <- protocol.ApprovalDecision{Approved: false, Reason: "denied in TUI"}
				m.pendingApproval = nil
				m.nextPrompt()
				m.appendSystem("Denied tool execution")
			}
			return m, nil
		}

		switch key {
		case "ctrl+c":
			if m.busy {
				m.rt.Engine.Cancel(m.sessionID)
				m.appendSystem("Cancelled active turn")
				return m, nil
			}
			return m, tea.Quit
		case "esc":
			if m.busy {
				m.rt.Engine.Cancel(m.sessionID)
				m.appendSystem("Cancelled active turn")
				return m, nil
			}
		case "pgup", "pgdown", "up", "down":
			var cmd tea.Cmd
			m.vp, cmd = m.vp.Update(msg)
			return m, cmd
		case "enter":
			text := strings.TrimSpace(m.input.Value())
			m.input.SetValue("")
			if text == "" {
				return m, nil
			}
			if m.pendingAsk != nil {
				m.pendingAsk.reply <- protocol.AskResponse{Answer: text}
				m.pendingAsk = nil
				m.input.Placeholder = "Ask Goru to code, /help, /model, /mode, /audit, or !shell..."
				m.nextPrompt()
				m.appendLine(userStyle.Render("answer> " + text))
				return m, nil
			}
			if m.busy {
				m.rt.Engine.Steer(m.sessionID, text)
				m.appendSystem("Queued steer: " + text)
				return m, nil
			}
			if strings.HasPrefix(text, "!") {
				return m, m.runShellEscape(strings.TrimSpace(text[1:]))
			}
			if strings.HasPrefix(text, "/") {
				if m.handleSlash(text) {
					return m, tea.Quit
				}
				return m, nil
			}
			m.appendLine(userStyle.Render("you> " + text))
			m.startTurn(text)
			return m, nil
		}
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m *model) flushStream() {
	if m.thinkBuf.Len() > 0 {
		if m.rt.Config.ShowThoughts {
			m.lines = append(m.lines, thinkStyle.Render("thought: "+strings.TrimSpace(m.thinkBuf.String())))
		}
		m.thinkBuf.Reset()
	}
	if m.streamBuf.Len() > 0 {
		raw := m.streamBuf.String()
		m.streamBuf.Reset()
		rendered := raw
		if out, err := glamour.RenderWithEnvironmentConfig(raw); err == nil {
			rendered = strings.TrimSpace(out)
		}
		m.lines = append(m.lines, rendered)
	}
	m.refreshViewport()
}

func (m *model) startTurn(prompt string) {
	m.busy = true
	post := func(msg tea.Msg) {
		select {
		case m.evCh <- msg:
		case <-m.ctx.Done():
		}
	}
	go func() {
		approvalHook := protocol.ApprovalHookFunc(func(ctx context.Context, req protocol.ApprovalRequest) (protocol.ApprovalDecision, error) {
			ch := make(chan protocol.ApprovalDecision, 1)
			post(approvalPromptMsg{req: req, reply: ch})
			select {
			case <-ctx.Done():
				return protocol.ApprovalDecision{Approved: false}, ctx.Err()
			case dec := <-ch:
				return dec, nil
			}
		})
		askHook := protocol.AskHookFunc(func(ctx context.Context, req protocol.AskRequest) (protocol.AskResponse, error) {
			ch := make(chan protocol.AskResponse, 1)
			post(askPromptMsg{req: req, reply: ch})
			select {
			case <-ctx.Done():
				return protocol.AskResponse{}, ctx.Err()
			case ans := <-ch:
				return ans, nil
			}
		})
		trace, err := m.rt.RunTurn(m.ctx, engine.TurnInput{
			SessionID:    m.sessionID,
			Prompt:       prompt,
			ApprovalHook: approvalHook,
			AskHook:      askHook,
		}, func(ev protocol.Event) {
			post(eventMsg(ev))
		})
		post(turnDoneMsg{trace: trace, err: err})
	}()
}

func (m *model) nextPrompt() {
	if m.pendingApproval != nil || m.pendingAsk != nil || len(m.queue) == 0 {
		return
	}
	switch v := m.queue[0].(type) {
	case approvalPromptMsg:
		m.pendingApproval = &v
	case askPromptMsg:
		m.pendingAsk = &v
		m.input.Placeholder = "Answer: " + v.req.Question
	}
	m.queue = m.queue[1:]
}

type shellDone string

func (m *model) runShellEscape(command string) tea.Cmd {
	tool, ok := m.rt.Registry.Get("run_command")
	if !ok {
		m.appendSystem("Shell disabled")
		return nil
	}
	m.appendLine(toolStyle.Render("$ " + command))
	ctx, cancel := context.WithCancel(m.ctx)
	m.shellCancel = cancel
	return func() tea.Msg {
		defer cancel()
		out, err := tool.Execute(ctx, map[string]any{"command": command})
		if err != nil {
			return shellDone(errStyle.Render(err.Error()))
		}
		return shellDone(strings.TrimSpace(out))
	}
}

func (m *model) handleSlash(line string) (quit bool) {
	fields := strings.Fields(line)
	cmd := strings.ToLower(fields[0])
	arg := strings.TrimSpace(strings.TrimPrefix(line, fields[0]))

	switch cmd {
	case "/quit", "/exit":
		return true
	case "/clear":
		m.lines = nil
		m.refreshViewport()
	case "/help":
		m.appendSystem("Commands: /model [provider] <model>, /mode <ask|auto-edit|read-only|full-auto>, /compact, /fork, /skills, /plugins, /mcp, /audit, /doctor, /reload, /clear, /quit, !<shell>")
	case "/mode":
		if arg == "" {
			m.appendSystem("Current mode: " + m.rt.Policy.SessionMode(m.sessionID))
		} else if err := m.rt.Policy.SetSessionMode(m.sessionID, arg); err != nil {
			m.appendSystem("Invalid mode: " + err.Error())
		} else {
			m.appendSystem("Mode set to " + m.rt.Policy.SessionMode(m.sessionID))
		}
	case "/model":
		if len(fields) == 1 {
			p, mod := m.rt.Engine.SessionModel(m.sessionID)
			m.appendSystem(fmt.Sprintf("Active model: %s / %s", p, mod))
		} else if len(fields) == 2 {
			if err := m.rt.SwitchSessionModel(m.sessionID, "", fields[1]); err != nil {
				m.appendLine(errStyle.Render(err.Error()))
			} else {
				m.appendSystem("Switched model to " + fields[1])
			}
		} else {
			if err := m.rt.SwitchSessionModel(m.sessionID, fields[1], fields[2]); err != nil {
				m.appendLine(errStyle.Render(err.Error()))
			} else {
				m.appendSystem("Switched to " + fields[1] + " / " + fields[2])
			}
		}
	case "/compact":
		if _, err := m.rt.Engine.Compact(m.ctx, m.sessionID, nil); err != nil {
			m.appendLine(errStyle.Render(err.Error()))
		} else {
			m.appendSystem("Conversation compacted")
		}
	case "/fork":
		if f, err := m.rt.Engine.Fork(m.ctx, m.sessionID, "", arg); err != nil {
			m.appendLine(errStyle.Render(err.Error()))
		} else {
			m.sessionID = f.ID
			m.appendSystem("Forked into session " + f.ID)
		}
	case "/skills":
		for _, s := range m.rt.ListSkills() {
			m.appendSystem(fmt.Sprintf("skill %-20s %s [%s]", s.Name, s.Description, s.Source))
		}
	case "/plugins":
		for _, p := range m.rt.Plugins.List() {
			m.appendSystem(fmt.Sprintf("plugin %-16s tools=%v err=%s", p.Name, p.Tools, p.Error))
		}
	case "/mcp":
		for _, s := range m.rt.MCP.Status() {
			m.appendSystem(fmt.Sprintf("mcp %-16s connected=%v tools=%d err=%s", s.Name, s.Connected, s.ToolCount, s.Error))
		}
	case "/audit":
		evts, _ := m.rt.Store.ListAudit(m.ctx, m.sessionID, 15)
		for _, a := range evts {
			m.appendSystem(fmt.Sprintf("[%s] %s/%s -> %s", a.Timestamp.Format("15:04:05"), a.Category, a.Action, a.Outcome))
		}
	case "/doctor":
		d := m.rt.Doctor()
		m.appendSystem(fmt.Sprintf("provider=%s/%s key=%v mode=%s sandbox=%s(%v) browser=%v tools=%d skills=%d",
			d.Provider, d.Model, d.APIKeyConfigured, d.ApprovalMode, d.Sandbox.Backend, d.Sandbox.Available, d.BrowserAvailable, d.ActiveTools, d.SkillsCount))
	case "/reload":
		if err := m.rt.Reload(m.ctx); err != nil {
			m.appendLine(errStyle.Render(err.Error()))
		} else {
			m.appendSystem("Reloaded skills, plugins, MCP, and instructions")
		}
	default:
		// Check plugin-registered commands, then custom markdown commands.
		name := strings.TrimPrefix(cmd, "/")
		if pCmd, ok := m.rt.Plugins.Command(name); ok {
			out, err := pCmd.Execute(m.ctx, arg)
			if err != nil {
				m.appendLine(errStyle.Render(err.Error()))
			} else {
				m.appendSystem(out)
			}
			return false
		}
		if cCmd, ok := m.rt.Commands[name]; ok {
			expanded := cCmd.Expand(arg)
			m.appendLine(userStyle.Render("you> " + expanded))
			m.startTurn(expanded)
			return false
		}
		m.appendLine(errStyle.Render("Unknown command: " + cmd + " (type /help)"))
	}
	return false
}

func (m *model) View() tea.View {
	prov, mod := m.rt.Engine.SessionModel(m.sessionID)
	hdr := headerStyle.Render(fmt.Sprintf("GORU v2  │  %s/%s  │  mode:%s  │  sandbox:%s  │  session:%s",
		prov, mod, m.rt.Policy.SessionMode(m.sessionID), cmp.Or(m.rt.Config.Sandbox.Mode, "off"), m.sessionID[:min(8, len(m.sessionID))]))

	body := m.vp.View()
	if m.pendingApproval != nil {
		req := m.pendingApproval.req
		detail := req.Diff
		if detail == "" {
			detail = protocol.MarshalJSONString(req.Args)
		}
		if len(detail) > 1200 {
			detail = strings.ToValidUTF8(detail[:1200], "") + "\n..."
		}
		modal := modalStyle.Render(fmt.Sprintf("Approval Required: %s (%s)\n\n%s\n\n[y] Allow once   [a] Same arguments this session   [n] Deny",
			req.ToolName, req.RiskLevel, detail))
		body = modal
	}

	state := "Ready"
	if m.busy {
		state = "Streaming... (type to steer, Esc to cancel)"
	}
	if len(m.queue) > 0 {
		state += fmt.Sprintf(" · %d waiting", len(m.queue))
	}
	status := statusStyle.Render(fmt.Sprintf("%s  │  tokens in:%d out:%d  │  $%.4f",
		state, m.usage.InputTokens, m.usage.OutputTokens, m.usage.CostUSD))

	v := tea.NewView(fmt.Sprintf("%s\n%s\n%s\n%s", hdr, body, m.input.View(), status))
	v.AltScreen = true
	return v
}
