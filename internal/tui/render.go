package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/plan"
	"github.com/zhimoe/aglet/internal/textutil"
)

var (
	headerStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	userStyle     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("4"))
	thoughtStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Italic(true)
	toolStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	dimStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	errorStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	infoStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	statusStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	approvalStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("3")).
			Padding(0, 1)
)

func lipglossNoStyle() lipgloss.Style { return lipgloss.NewStyle() }

func lipglossHeight(s string) int { return lipgloss.Height(s) }

func (m *Model) renderTranscript() string {
	var b strings.Builder
	for _, it := range m.items {
		switch it.kind {
		case itemUser:
			b.WriteString(userStyle.Render("you: ") + it.text)
		case itemAssistant:
			if it.streaming {
				b.WriteString(it.text)
			} else {
				b.WriteString(m.renderMarkdown(it))
			}
		case itemThought:
			if !m.cfg.ShowThoughts {
				continue
			}
			b.WriteString(thoughtStyle.Render("thinking: " + it.text))
		case itemTool:
			status := it.toolStatus
			if status == "" {
				status = "pending"
			}
			b.WriteString(toolStyle.Render(fmt.Sprintf("⚙ %s [%s] %s", it.toolName, status, it.toolArgs)))
			if it.toolOutput != "" && !m.collapsedTools {
				b.WriteString("\n" + dimStyle.Render(textutil.ClipRunes(it.toolOutput, 4000, "...")))
			}
		case itemError:
			b.WriteString(errorStyle.Render("error: " + it.text))
		case itemInfo:
			b.WriteString(infoStyle.Render(it.text))
		case itemPlan:
			b.WriteString(m.renderPlan())
		}
		b.WriteString("\n\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m *Model) renderHeader() string {
	sid := textutil.ClipRunes(m.sessionID, 8, "")
	mode := m.approvalMode
	if m.reviewMode {
		mode = config.ApprovalReadOnly
	}
	s := fmt.Sprintf("aglet  %s/%s  session %s  mode %s  %s", m.cfg.Profile, m.cfg.ModelName, sid, mode, m.cfg.Workspace)
	if m.width > 0 {
		s = ansi.Truncate(s, m.width, "…")
	}
	return headerStyle.Render(s)
}

func (m *Model) renderStatus() string {
	var s string
	switch {
	case m.pending != nil:
		s = "approval required · y allow once · a always · n/esc deny"
	case m.busy:
		s = m.sp.View() + " working · esc cancel"
	default:
		s = "enter send · ctrl+j newline · esc clear · ctrl+c quit"
	}
	if m.busy && !m.started.IsZero() {
		s += " · " + time.Since(m.started).Round(time.Second).String()
	} else if m.elapsed > 0 {
		s += " · " + m.elapsed.Round(time.Millisecond).String()
	}
	if n := len(m.images); n > 0 {
		s += fmt.Sprintf(" · %d image(s) attached", n)
	}
	if count := len(m.followups); count > 0 {
		s += fmt.Sprintf(" · %d queued", count)
	}
	if m.latestPrompt > 0 && m.cfg.Runtime != nil {
		if window := m.cfg.Runtime.ContextWindow(); window > 0 {
			s += fmt.Sprintf(" · context ~%.0f%%", float64(m.latestPrompt)*100/float64(window))
		}
	}
	if n := len(m.planSteps); n > 0 {
		done := 0
		for _, st := range m.planSteps {
			if st.Status == plan.StatusCompleted {
				done++
			}
		}
		s += fmt.Sprintf(" · plan %d/%d", done, n)
	}
	if m.usage.Total > 0 {
		s += fmt.Sprintf(" · tokens %d/%d/%d", m.usage.Prompt, m.usage.Completion, m.usage.Total)
	}
	if m.width > 0 {
		s = ansi.Truncate(s, m.width, "…")
	}
	return statusStyle.Render(s)
}

func (m *Model) renderMarkdown(it *item) string {
	if strings.TrimSpace(it.text) == "" {
		return ""
	}
	width := max(20, m.width-4)
	key := fmt.Sprintf("%d:%s", width, it.text)
	if it.renderedKey == key && it.rendered != "" {
		return it.rendered
	}
	if m.mdRenderer == nil || m.mdWidth != width {
		r, err := glamour.NewTermRenderer(
			glamour.WithStylePath("dark"),
			glamour.WithWordWrap(width),
		)
		if err != nil {
			return it.text
		}
		m.mdRenderer = r
		m.mdWidth = width
	}
	out, err := m.mdRenderer.Render(it.text)
	if err != nil {
		return it.text
	}
	out = strings.TrimRight(out, "\n")
	it.rendered = out
	it.renderedKey = key
	return out
}

func (m *Model) renderPlan() string {
	if len(m.planSteps) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Plan:\n")
	for i, step := range m.planSteps {
		mark := "[ ]"
		style := statusStyle
		switch step.Status {
		case plan.StatusInProgress:
			mark = "[~]"
			style = infoStyle
		case plan.StatusCompleted:
			mark = "[x]"
			style = dimStyle
		}
		b.WriteString(style.Render(fmt.Sprintf("  %s %d. %s", mark, i+1, step.Step)))
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m *Model) approvalRows() int {
	if m.height <= 0 {
		return 12
	}
	return max(0, m.height-7)
}

func (m *Model) approvalBody() []string {
	req := m.pending.req
	var lines []string
	if req.Summary != "" {
		lines = append(lines, strings.Split(req.Summary, "\n")...)
	}
	if len(req.Args) > 0 {
		lines = append(lines, strings.Split(prettyArgs(req.Args), "\n")...)
	}
	if req.Diff != "" {
		lines = append(lines, "diff:")
		for line := range strings.SplitSeq(strings.TrimRight(req.Diff, "\n"), "\n") {
			lines = append(lines, strings.ReplaceAll(line, "\t", "    "))
		}
	}
	return lines
}

func (m *Model) scrollApproval(delta int) {
	last := max(0, len(m.approvalBody())-m.approvalRows())
	m.pending.offset = max(0, min(last, m.pending.offset+delta))
}

func (m *Model) renderApproval() string {
	req := m.pending.req
	head := "Approve " + req.ToolName
	if req.Server != "" {
		head += " (" + req.Server + ")"
	}
	if req.Agent != "" && req.Agent != "aglet" {
		head += " from " + req.Agent
	}
	width := m.width
	if width <= 0 {
		width = 60
	}
	footer := "y once · a session · n/esc deny"
	if m.height > 0 && m.height < 7 || width < 5 {
		return ansi.Truncate(head+" · "+footer, width, "…")
	}
	body := m.approvalBody()
	rows := min(m.approvalRows(), len(body))
	offset := max(0, min(m.pending.offset, len(body)-rows))
	if rows < len(body) && rows > 0 {
		head += fmt.Sprintf("  %d–%d/%d · ↑↓", offset+1, offset+rows, len(body))
	}
	innerWidth := max(1, width-4)
	lines := []string{ansi.Truncate(head, innerWidth, "…")}
	for _, line := range body[offset : offset+rows] {
		part := ansi.Truncate(line, innerWidth, "…")
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			part = headerStyle.Render(part)
		case strings.HasPrefix(line, "@@"):
			part = infoStyle.Render(part)
		case strings.HasPrefix(line, "+"):
			part = lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Render(part)
		case strings.HasPrefix(line, "-"):
			part = errorStyle.Render(part)
		}
		lines = append(lines, part)
	}
	lines = append(lines, ansi.Truncate(footer, innerWidth, "…"))
	return approvalStyle.Render(strings.Join(lines, "\n"))
}

func prettyArgs(v map[string]any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprint(v)
	}
	return textutil.ClipBytes(string(b), 1200, "...")
}
