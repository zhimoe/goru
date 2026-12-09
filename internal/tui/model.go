package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"google.golang.org/genai"

	"github.com/zhimoe/aglet/internal/agent"
	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/permissions"
	"github.com/zhimoe/aglet/internal/plan"
	"github.com/zhimoe/aglet/internal/textutil"
)

// Config is the immutable setup passed to the TUI model.
type Config struct {
	Runtime      *agent.Runtime
	Context      context.Context
	MCPConfig    func() (map[string]config.MCPServerConfig, error)
	Profile      string
	ModelName    string
	SessionID    string
	Workspace    string
	ShowThoughts bool
	ApprovalMode string
	History      []agent.Event
}

type itemKind int

const (
	itemUser itemKind = iota
	itemAssistant
	itemThought
	itemTool
	itemError
	itemInfo
	itemPlan
)

type item struct {
	kind        itemKind
	text        string
	streaming   bool
	toolID      string
	toolName    string
	toolArgs    string
	toolStatus  string
	toolOutput  string
	rendered    string
	renderedKey string
}

type approvalState struct {
	req    permissions.ApprovalRequest
	resp   chan permissions.Decision
	offset int
}

type queuedPrompt struct {
	text   string
	images []*genai.Part
}

// Model is the Bubble Tea model.
type Model struct {
	cfg Config

	vp viewport.Model
	ta textarea.Model
	sp spinner.Model

	width  int
	height int

	items          []*item
	usage          agent.Usage
	planSteps      []plan.Step
	pending        *approvalState
	queue          []*approvalState
	approvalMode   string
	inputHistory   []string
	historyIndex   int
	draft          string
	followups      []queuedPrompt
	images         []*genai.Part
	collapsedTools bool
	switching      bool
	latestPrompt   int32
	started        time.Time
	elapsed        time.Duration
	reviewMode     bool
	sessionID      string

	mdRenderer *glamour.TermRenderer
	mdWidth    int

	busy   bool
	runID  int
	ch     <-chan agent.Event
	shell  <-chan shellEvent
	cancel context.CancelFunc
}

type eventMsg struct {
	run int
	ev  agent.Event
}

type streamClosedMsg struct{ run int }

func NewModel(cfg Config) *Model {
	ta := textarea.New()
	ta.Placeholder = "Ask aglet to do something… (Enter to send, Ctrl+J for newline)"
	ta.Prompt = "┃ "
	ta.ShowLineNumbers = false
	ta.SetVirtualCursor(false)
	ta.SetHeight(3)
	ta.KeyMap.InsertNewline.SetEnabled(false)
	s := ta.Styles()
	s.Focused.CursorLine = lipglossNoStyle()
	ta.SetStyles(s)
	ta.Focus()

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = statusStyle

	sessionID := cfg.SessionID
	if sessionID == "" && cfg.Runtime != nil {
		sessionID = cfg.Runtime.SessionID()
	}
	approvalMode := cfg.ApprovalMode
	if approvalMode == "" && cfg.Runtime != nil {
		approvalMode = cfg.Runtime.ApprovalMode()
	}
	m := &Model{
		cfg:          cfg,
		vp:           viewport.New(viewport.WithWidth(80), viewport.WithHeight(20)),
		ta:           ta,
		sp:           sp,
		sessionID:    sessionID,
		approvalMode: approvalMode,
	}
	for _, ev := range cfg.History {
		m.applyEvent(ev)
	}
	m.historyIndex = len(m.inputHistory)
	if len(m.items) == 0 {
		m.items = append(m.items, &item{
			kind: itemInfo,
			text: "aglet ready. Type a request, or /help for commands.",
		})
	}
	m.layout()
	m.refresh()
	return m
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.ta.Focus(), textarea.Blink, m.sp.Tick)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		return m, nil
	case tea.MouseWheelMsg:
		if m.pending != nil {
			switch msg.Mouse().Button {
			case tea.MouseWheelUp:
				m.scrollApproval(-3)
			case tea.MouseWheelDown:
				m.scrollApproval(3)
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.PasteMsg:
		var cmd tea.Cmd
		m.ta, cmd = m.ta.Update(msg)
		return m, cmd
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.sp, cmd = m.sp.Update(msg)
		return m, cmd
	case approvalRequestMsg:
		if msg.ctx != nil && msg.ctx.Err() != nil {
			return m, nil
		}
		st := &approvalState{req: msg.req, resp: msg.resp}
		if m.pending == nil {
			m.pending = st
		} else {
			m.queue = append(m.queue, st)
		}
		m.refresh()
		return m, nil
	case approvalCanceledMsg:
		if m.pending != nil && m.pending.resp == msg.resp {
			m.respondPending(permissions.DecisionDeny)
		} else {
			m.queue = slices.DeleteFunc(m.queue, func(st *approvalState) bool { return st.resp == msg.resp })
		}
		return m, nil
	case eventMsg:
		if msg.run != m.runID {
			return m, nil
		}
		m.applyEvent(msg.ev)
		if msg.ev.Type == agent.EventDone {
			return m, m.finishRun()
		}
		m.refresh()
		return m, waitForEvent(m.ch, msg.run)
	case streamClosedMsg:
		if msg.run == m.runID {
			return m, m.finishRun()
		}
		return m, nil
	case shellEventMsg:
		if msg.event.run != m.runID {
			return m, nil
		}
		ev := msg.event
		status := "ok"
		if ev.err != nil || ev.timedOut || ev.exitCode != 0 {
			status = "error"
		}
		output := ev.output
		if ev.err != nil {
			output += "\n" + ev.err.Error()
		}
		if ev.timedOut {
			output += "\n[command timed out]"
		}
		m.items = append(m.items, &item{
			kind: itemTool, toolName: "run_command", toolArgs: ev.command,
			toolStatus: status, toolOutput: output,
		})
		return m, m.finishRun()
	case sessionsMsg:
		if msg.err != nil {
			m.items = append(m.items, &item{kind: itemError, text: msg.err.Error()})
		} else if len(msg.infos) == 0 {
			m.items = append(m.items, &item{kind: itemInfo, text: "no sessions"})
		} else {
			var b strings.Builder
			b.WriteString("Sessions (newest first):\n")
			for i := len(msg.infos) - 1; i >= 0; i-- {
				in := msg.infos[i]
				label := in.ID
				if in.Name != "" {
					label += " (" + in.Name + ")"
				}
				fmt.Fprintf(&b, "  %s  %s  %d events  %s\n", label, in.UpdatedAt.Format("2006-01-02 15:04"), in.Events, in.Preview)
			}
			b.WriteString("Use /resume <id> to switch.")
			m.items = append(m.items, &item{kind: itemInfo, text: b.String()})
		}
		m.refresh()
		return m, nil
	case resumedMsg:
		m.switching = false
		if msg.err != nil {
			m.items = append(m.items, &item{kind: itemError, text: msg.err.Error()})
			m.refresh()
			return m, nil
		}
		m.sessionID = msg.id
		m.cfg.SessionID = msg.id
		m.items = nil
		m.images = nil
		m.inputHistory = nil
		m.planSteps = nil
		m.usage = agent.Usage{}
		m.latestPrompt = 0
		m.elapsed = 0
		m.mdRenderer = nil
		m.mdWidth = 0
		m.busy = false
		m.cancel = nil
		if msg.fresh {
			m.items = append(m.items, &item{kind: itemInfo, text: "new session " + msg.id})
		} else {
			for _, ev := range msg.history {
				m.applyEvent(ev)
			}
			m.items = append(m.items, &item{kind: itemInfo, text: "resumed session " + msg.id})
		}
		m.historyIndex = len(m.inputHistory)
		m.draft = ""
		m.vp.GotoBottom()
		m.refresh()
		return m, nil
	case mcpReloadedMsg:
		m.switching = false
		if msg.err != nil {
			m.items = append(m.items, &item{kind: itemError, text: msg.err.Error()})
		} else {
			m.items = append(m.items, &item{kind: itemInfo, text: "MCP servers reloaded"})
		}
		m.refresh()
		return m, nil
	case diffMsg:
		if msg.err != nil {
			m.items = append(m.items, &item{kind: itemError, text: msg.err.Error()})
		} else if strings.TrimSpace(msg.text) == "" {
			m.items = append(m.items, &item{kind: itemInfo, text: "no uncommitted changes"})
		} else {
			m.items = append(m.items, &item{kind: itemInfo, text: msg.text})
		}
		m.refresh()
		return m, nil
	}
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	return m, cmd
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.pending != nil {
		switch msg.String() {
		case "y", "Y":
			m.respondPending(permissions.DecisionAllowOnce)
		case "a", "A":
			m.respondPending(permissions.DecisionAllowSession)
		case "up":
			m.scrollApproval(-1)
		case "down":
			m.scrollApproval(1)
		case "pgup":
			m.scrollApproval(-max(1, m.approvalRows()-1))
		case "pgdown":
			m.scrollApproval(max(1, m.approvalRows()-1))
		case "n", "N", "esc":
			m.respondPending(permissions.DecisionDeny)
		case "ctrl+c":
			m.respondPending(permissions.DecisionDeny)
			m.cancelRun()
			return m, m.startNextPrompt()
		}
		return m, nil
	}

	switch msg.String() {
	case "ctrl+c":
		if m.busy {
			m.cancelRun()
			return m, m.startNextPrompt()
		}
		m.denyAll()
		return m, tea.Quit
	case "esc":
		if m.busy {
			m.cancelRun()
			return m, m.startNextPrompt()
		}
		m.resetInput()
		return m, nil
	case "up", "down":
		if m.recallInput(msg.String()) {
			return m, nil
		}
	case "tab":
		m.completeInput()
		return m, nil
	case "enter":
		text := strings.TrimSpace(m.ta.Value())
		if (text == "" && len(m.images) == 0) || m.switching {
			return m, nil
		}
		if command, shell := strings.CutPrefix(text, "!"); shell {
			command = strings.TrimSpace(command)
			if m.busy || command == "" {
				return m, nil
			}
			m.rememberInput(text)
			m.items = append(m.items, &item{kind: itemUser, text: "!" + command})
			m.busy = true
			m.markNotStreaming()
			m.refresh()
			return m, m.startShell(command)
		}
		if strings.HasPrefix(text, "/") {
			m.rememberInput(text)
			return m.handleSlash(text)
		}
		if m.busy {
			if len(m.followups) < 16 {
				m.followups = append(m.followups, queuedPrompt{text: text, images: m.images})
				m.images = nil
				m.rememberInput(text)
			}
			return m, nil
		}
		m.rememberInput(text)
		prompt := queuedPrompt{text: text, images: m.images}
		m.images = nil
		return m, m.submitPrompt(prompt)
	case "pgup", "pgdown":
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd
	}
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	return m, cmd
}

func (m *Model) submitPrompt(prompt queuedPrompt) tea.Cmd {
	text := prompt.text
	for _, image := range prompt.images {
		text += " [image: " + image.InlineData.DisplayName + "]"
	}
	m.items = append(m.items, &item{kind: itemUser, text: strings.TrimSpace(text)})
	m.busy = true
	m.markNotStreaming()
	m.refresh()
	return m.startRun(prompt.text, prompt.images...)
}

func (m *Model) startNextPrompt() tea.Cmd {
	if len(m.followups) == 0 {
		return nil
	}
	text := m.followups[0]
	m.followups = slices.Delete(m.followups, 0, 1)
	return m.submitPrompt(text)
}

func (m *Model) finishRun() tea.Cmd {
	m.reviewMode = false
	m.busy = false
	if m.cancel != nil {
		m.cancel()
	}
	m.cancel = nil
	if !m.started.IsZero() {
		m.elapsed = time.Since(m.started)
		m.started = time.Time{}
	}
	m.denyAll()
	m.markNotStreaming()
	m.refresh()
	return m.startNextPrompt()
}

func (m *Model) runContext() (context.Context, context.CancelFunc) {
	parent := m.cfg.Context
	if parent == nil {
		parent = context.Background()
	}
	m.started = time.Now()
	return context.WithCancel(parent)
}

func (m *Model) startRun(prompt string, images ...*genai.Part) tea.Cmd {
	m.runID++
	run := m.runID
	ctx, cancel := m.runContext()
	if m.reviewMode {
		ctx = permissions.WithReadOnly(ctx)
	}
	m.cancel = cancel
	ch := make(chan agent.Event, 256)
	m.ch = ch

	go func() {
		defer close(ch)
		_ = m.cfg.Runtime.RunWithImages(ctx, prompt, images, func(ev agent.Event) {
			select {
			case ch <- ev:
			case <-ctx.Done():
			}
		})
	}()
	return waitForEvent(ch, run)
}

func (m *Model) startShell(command string) tea.Cmd {
	m.runID++
	run := m.runID
	ctx, cancel := m.runContext()
	m.cancel = cancel
	m.shell = startShellRun(m.cfg.Runtime, command, run, ctx)
	return waitShell(m.shell, run)
}

func waitForEvent(ch <-chan agent.Event, run int) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return streamClosedMsg{run: run}
		}
		return eventMsg{run: run, ev: ev}
	}
}

func (m *Model) cancelRun() {
	if m.cancel != nil {
		m.cancel()
	}
	m.denyAll()
	m.cancel = nil
	m.busy = false
	m.reviewMode = false
	if !m.started.IsZero() {
		m.elapsed = time.Since(m.started)
		m.started = time.Time{}
	}
	m.runID++
	m.markNotStreaming()
	m.items = append(m.items, &item{kind: itemInfo, text: "cancelled"})
	m.refresh()
}

func (m *Model) respondPending(d permissions.Decision) {
	if m.pending == nil {
		return
	}
	select {
	case m.pending.resp <- d:
	default:
	}
	m.pending = nil
	if len(m.queue) > 0 {
		m.pending = m.queue[0]
		m.queue = m.queue[1:]
	}
	m.refresh()
}

func (m *Model) denyAll() {
	if m.pending != nil {
		select {
		case m.pending.resp <- permissions.DecisionDeny:
		default:
		}
		m.pending = nil
	}
	for _, q := range m.queue {
		select {
		case q.resp <- permissions.DecisionDeny:
		default:
		}
	}
	m.queue = nil
}

func (m *Model) applyEvent(ev agent.Event) {
	switch ev.Type {
	case agent.EventTextDelta:
		if ev.Author == "user" {
			m.inputHistory = append(m.inputHistory, ev.Text)
			m.items = append(m.items, &item{kind: itemUser, text: ev.Text})
			return
		}
		idx := m.ensureStreaming(itemAssistant)
		m.items[idx].text += ev.Text
	case agent.EventThought:
		if !m.cfg.ShowThoughts {
			return
		}
		idx := m.ensureStreaming(itemThought)
		m.items[idx].text += ev.Text
	case agent.EventToolCall:
		if ev.Call == nil {
			return
		}
		m.markNotStreaming()
		m.items = append(m.items, &item{
			kind:       itemTool,
			toolID:     ev.Call.ID,
			toolName:   ev.Call.Name,
			toolArgs:   compactArgs(ev.Call.Args),
			toolStatus: "running",
		})
	case agent.EventToolResult:
		if ev.Result == nil {
			return
		}
		for _, it := range m.items {
			if it.kind == itemTool && it.toolID == ev.Result.ID {
				it.toolOutput = ev.Result.Text
				if ev.Result.IsError {
					it.toolStatus = "error"
				} else {
					it.toolStatus = "ok"
				}
				break
			}
		}
		m.markNotStreaming()
	case agent.EventUsage:
		if ev.Usage != nil {
			m.latestPrompt = ev.Usage.Prompt
			m.usage.Prompt += ev.Usage.Prompt
			m.usage.Completion += ev.Usage.Completion
			m.usage.Total += ev.Usage.Total
		}
	case agent.EventError:
		if ev.Err != nil {
			m.items = append(m.items, &item{kind: itemError, text: ev.Err.Error()})
			m.markNotStreaming()
		}
	case agent.EventPlan:
		m.planSteps = append([]plan.Step(nil), ev.Plan...)
		m.updatePlanItem()
		m.markNotStreaming()
	case agent.EventNotice:
		if strings.TrimSpace(ev.Text) != "" {
			m.markNotStreaming()
			m.items = append(m.items, &item{kind: itemInfo, text: ev.Text})
		}
	}
}

func (m *Model) updatePlanItem() {
	for i, it := range m.items {
		if it.kind == itemPlan {
			m.items = append(m.items[:i], m.items[i+1:]...)
			break
		}
	}
	if len(m.planSteps) > 0 {
		m.items = append(m.items, &item{kind: itemPlan})
	}
}

func (m *Model) ensureStreaming(kind itemKind) int {
	if n := len(m.items); n > 0 {
		last := m.items[n-1]
		if last.kind == kind && last.streaming {
			return n - 1
		}
	}
	m.items = append(m.items, &item{kind: kind, streaming: true})
	return len(m.items) - 1
}

func (m *Model) markNotStreaming() {
	for _, it := range m.items {
		it.streaming = false
	}
}

func (m *Model) layout() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	m.ta.SetWidth(max(1, m.width))
	m.ta.SetHeight(min(3, max(1, m.height-3)))
	m.vp.SetWidth(max(1, m.width))
	m.mdRenderer = nil
	m.mdWidth = 0
	for _, it := range m.items {
		it.rendered = ""
		it.renderedKey = ""
	}
	m.refresh()
}

func (m *Model) refresh() {
	follow := m.vp.AtBottom()
	if m.height > 0 {
		bottomHeight := m.ta.Height()
		if m.pending != nil {
			bottomHeight = lipglossHeight(m.renderApproval())
		}
		m.vp.SetHeight(max(1, m.height-bottomHeight-2))
	}
	m.vp.SetContent(m.renderTranscript())
	if follow {
		m.vp.GotoBottom()
	}
}

func (m *Model) View() tea.View {
	header := m.renderHeader()
	vpView := m.vp.View()
	status := m.renderStatus()
	bottom := m.ta.View()
	if m.pending != nil {
		bottom = m.renderApproval()
	}
	panels := []string{header, vpView, status, bottom}
	cursorY := lipglossHeight(header) + lipglossHeight(vpView) + lipglossHeight(status)
	if m.height > 0 && m.height < len(panels) {
		panels = panels[len(panels)-m.height:]
		cursorY = max(0, m.height-1)
	}
	content := strings.Join(panels, "\n")
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	if m.pending == nil {
		if c := m.ta.Cursor(); c != nil {
			c.Y += cursorY
			v.Cursor = c
		}
	}
	return v
}

func compactArgs(v map[string]any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return textutil.ClipBytes(string(b), 300, "...")
}
