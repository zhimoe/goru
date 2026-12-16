package tui

import (
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/zhimoe/mote/internal/config"
	"github.com/zhimoe/mote/internal/core/runtime"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/version"
)

type entryKind int

const (
	entryNotice entryKind = iota
	entryUser
	entryAssistant
	entryThinking
	entryTool
	entryError
	entryReceipt
	entryRaw
)

type entry struct {
	kind      entryKind
	text      string
	title     string
	detail    string
	meta      string
	messageID string
	lines     []string
	isError   bool
	running   bool
	expanded  bool
	activity  activityCounts

	rendered         []string
	renderedWidth    int
	renderedThoughts bool
	renderedOK       bool
}

// ---------------------------------------------------------------------------
// Text helpers

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\t", "  ")), " ")
}

func truncateCells(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	return xansi.Truncate(s, width, "…")
}

func fitLine(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return xansi.Truncate(s, width, "")
}

func padCells(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

func spaces(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(" ", n)
}

func wrapCells(s string, width int) []string {
	width = max(1, width)
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\t", "  ")
	var out []string
	for _, logical := range strings.Split(s, "\n") {
		if logical == "" {
			out = append(out, "")
			continue
		}
		wrapped := xansi.Wordwrap(logical, width, "")
		for _, line := range strings.Split(wrapped, "\n") {
			if lipgloss.Width(line) > width {
				out = append(out, strings.Split(xansi.Hardwrap(line, width, false), "\n")...)
				continue
			}
			out = append(out, line)
		}
	}
	return out
}

func formatCompact(n int) string {
	switch {
	case n < 0:
		return "0"
	case n < 1000:
		return fmt.Sprintf("%d", n)
	case n < 10000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	case n < 1000000:
		return fmt.Sprintf("%dk", n/1000)
	default:
		return fmt.Sprintf("%.1fM", float64(n)/1000000)
	}
}

func shortenPath(p string, maxCols int) string {
	if p == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		prefix := home + string(os.PathSeparator)
		if goruntime.GOOS == "windows" {
			if strings.EqualFold(p, home) {
				p = "~"
			} else if len(p) > len(prefix) && strings.EqualFold(p[:len(prefix)], prefix) {
				p = "~" + p[len(home):]
			}
		} else if p == home || strings.HasPrefix(p, prefix) {
			p = "~" + strings.TrimPrefix(p, home)
		}
	}
	if lipgloss.Width(p) <= maxCols {
		return p
	}
	parts := strings.Split(filepath.ToSlash(p), "/")
	if len(parts) >= 2 {
		tail := "…/" + parts[len(parts)-2] + "/" + parts[len(parts)-1]
		if lipgloss.Width(tail) <= maxCols {
			return tail
		}
	}
	return truncateCells(p, maxCols)
}

func detectGitBranch(dir string) string {
	cur := dir
	for {
		gitPath := filepath.Join(cur, ".git")
		if info, err := os.Stat(gitPath); err == nil {
			headPath := filepath.Join(gitPath, "HEAD")
			if !info.IsDir() {
				data, err := os.ReadFile(gitPath)
				if err != nil {
					return ""
				}
				line := strings.TrimSpace(string(data))
				if rest, ok := strings.CutPrefix(line, "gitdir:"); ok {
					gitDir := strings.TrimSpace(rest)
					if !filepath.IsAbs(gitDir) {
						gitDir = filepath.Join(cur, gitDir)
					}
					headPath = filepath.Join(gitDir, "HEAD")
				}
			}
			data, err := os.ReadFile(headPath)
			if err != nil {
				return ""
			}
			head := strings.TrimSpace(string(data))
			if ref, ok := strings.CutPrefix(head, "ref: refs/heads/"); ok {
				return ref
			}
			if len(head) >= 7 {
				return head[:7]
			}
			return ""
		}
		parent := filepath.Dir(cur)
		if parent == cur || parent == "" {
			return ""
		}
		cur = parent
	}
}

func lastRunes(s string, n int) string {
	if n <= 0 || s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[len(runes)-n:])
}

// ---------------------------------------------------------------------------
// Banner

const (
	bannerLabelWidth = 10
	bannerShortcuts  = "/help · /login · /model · Tab complete · Ctrl+O expand · Esc stop"
)

func buildBanner(rt *runtime.Runtime, sessionID string, width int) []string {
	if rt == nil {
		return nil
	}
	// Span the full content width so the longest row (Shortcuts) has room to
	// stay on a single line instead of wrapping under the label column.
	bw := max(8, width)
	rule := bannerRuleStyle.Render(strings.Repeat("─", bw))
	title := brandStyle.Render("◆ mote") + textStyle.Render(" · v"+versionString())
	const slogan = "Go-native agent kernel"
	subtitle := "Terminal coding agent · workspace-scoped tools · approval-gated actions"

	var out []string
	out = append(out, rule)
	if 2+lipgloss.Width(title)+3+lipgloss.Width(slogan) <= bw {
		out = append(out, "  "+title+textStyle.Render("  —  "+slogan))
	} else {
		out = append(out, "  "+title)
		for _, line := range wrapCells(slogan, bw-4) {
			out = append(out, "    "+textStyle.Render(line))
		}
	}
	for _, line := range wrapCells(subtitle, bw-4) {
		out = append(out, "    "+mutedStyle.Render(line))
	}
	out = append(out, "")

	prov, model := rt.Engine.SessionModel(sessionID)
	prof := rt.Config.Profiles[prov]
	keyOK := prof.Keyless() || rt.Config.ResolveAPIKey(rt.Credentials, prov) != ""
	modelText := prov + "/" + model
	if prof.ReasoningEffort != "" && prof.ReasoningEffort != "off" {
		modelText += ":" + prof.ReasoningEffort
	}
	if keyOK {
		modelText += " ✓"
	} else {
		modelText += " (no key — run /login)"
	}

	active, deferred := rt.Registry.ListNames()
	skills := len(rt.ListSkills())
	commands := len(rt.Commands)
	plugins := len(rt.Plugins.List())
	connected := 0
	for _, s := range rt.MCP.Status() {
		if s.Connected {
			connected++
		}
	}
	var resources []string
	resources = append(resources, fmt.Sprintf("%d tools", len(active)+len(deferred)))
	if skills > 0 {
		resources = append(resources, fmt.Sprintf("%d skills", skills))
	}
	if commands > 0 {
		resources = append(resources, fmt.Sprintf("%d commands", commands))
	}
	if connected > 0 {
		resources = append(resources, fmt.Sprintf("%d MCP", connected))
	}
	if plugins > 0 {
		resources = append(resources, fmt.Sprintf("%d plugins", plugins))
	}
	if mode := rt.Config.Sandbox.Mode; mode != "" {
		resources = append(resources, "sandbox:"+mode)
	}

	modelStyle := textStyle
	if !keyOK {
		modelStyle = warningStyle
	}
	out = append(out, bannerRow("Model", modelText, bw, modelStyle)...)
	out = append(out, bannerRow("Resources", strings.Join(resources, " · "), bw, mutedStyle)...)
	out = append(out, bannerRowNoWrap("Shortcuts", bannerShortcuts, bw, mutedStyle)...)
	out = append(out, rule)
	out = append(out, "")

	for _, warning := range bannerDiagnostics(rt) {
		for _, line := range wrapCells("! "+warning, bw-2) {
			out = append(out, "  "+warningStyle.Render(line))
		}
	}
	return out
}

func bannerRow(label, value string, width int, style lipgloss.Style) []string {
	if width-bannerLabelWidth-4 >= 20 {
		lines := wrapCells(value, width-bannerLabelWidth-4)
		out := make([]string, 0, len(lines))
		for i, line := range lines {
			if i == 0 {
				out = append(out, "    "+dimStyle.Render(padCells(label, bannerLabelWidth))+style.Render(line))
			} else {
				out = append(out, spaces(4+bannerLabelWidth)+style.Render(line))
			}
		}
		return out
	}
	out := []string{"    " + dimStyle.Render(label)}
	for _, line := range wrapCells(value, width-6) {
		out = append(out, "      "+style.Render(line))
	}
	return out
}

// bannerRowNoWrap renders a banner row on exactly one line. Narrow terminals
// truncate the value instead of wrapping it, so labels and their values stay
// associated on the same terminal row.
func bannerRowNoWrap(label, value string, width int, style lipgloss.Style) []string {
	if width-bannerLabelWidth-4 >= 20 {
		value = truncateCells(value, width-bannerLabelWidth-4)
		return []string{"    " + dimStyle.Render(padCells(label, bannerLabelWidth)) + style.Render(value)}
	}
	value = truncateCells(value, max(6, width-lipgloss.Width(label)-6))
	return []string{"    " + dimStyle.Render(label) + " " + style.Render(value)}
}

func bannerDiagnostics(rt *runtime.Runtime) []string {
	var out []string
	for _, s := range rt.MCP.Status() {
		if !s.Connected && s.Error != "" {
			out = append(out, "MCP "+s.Name+": "+sanitizeOutput(s.Error))
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Markdown

var markdownCache struct {
	mu    sync.Mutex
	width int
	light bool
	r     *glamour.TermRenderer
}

func renderMarkdown(text string, width int) string {
	width = max(20, width)
	text = stripControl(text)
	markdownCache.mu.Lock()
	if markdownCache.r == nil || markdownCache.width != width || markdownCache.light != (theme.name == "light") {
		// Render the structural Markdown even without color, then strip ANSI.
		opts := []glamour.TermRendererOption{
			glamour.WithWordWrap(width),
			glamour.WithStyles(markdownStyle(theme)),
		}
		r, err := glamour.NewTermRenderer(opts...)
		if err != nil {
			markdownCache.mu.Unlock()
			return strings.Join(wrapCells(text, width), "\n")
		}
		markdownCache.r = r
		markdownCache.width = width
		markdownCache.light = theme.name == "light"
	}
	out, err := markdownCache.r.Render(text)
	markdownCache.mu.Unlock()
	if err != nil {
		return strings.Join(wrapCells(text, width), "\n")
	}
	if !theme.colorsOn {
		out = xansi.Strip(out)
	}
	return strings.TrimRight(out, "\n")
}

func markdownStyle(p palette) ansi.StyleConfig {
	base := styles.DarkStyleConfig
	if p.name == "light" {
		base = styles.LightStyleConfig
	}
	str := func(v string) *string { return &v }
	yes := func(v bool) *bool { return &v }
	set := func(block *ansi.StyleBlock, color string, bold bool) {
		block.Color = str(color)
		block.Bold = yes(bold)
	}
	set(&base.Document, string(p.text), false)
	margin := uint(0)
	base.Document.Margin = &margin
	set(&base.Heading, string(p.accent), true)
	set(&base.H1, string(p.accent), true)
	set(&base.H2, string(p.accent), true)
	set(&base.H3, string(p.info), true)
	base.H1.BackgroundColor = nil
	base.H1.Prefix, base.H1.Suffix = "", ""
	base.H2.Prefix, base.H2.Suffix = "", ""
	base.H3.Prefix, base.H3.Suffix = "", ""
	for _, block := range []*ansi.StyleBlock{&base.H4, &base.H5, &base.H6} {
		set(block, string(p.info), true)
		block.Prefix, block.Suffix = "", ""
	}
	base.Text.Color = str(string(p.text))
	base.Paragraph.Color = str(string(p.text))
	base.Strong.Color = str(string(p.text))
	base.Strong.Bold = yes(true)
	base.Emph.Color = str(string(p.text))
	base.Emph.Italic = yes(true)
	base.Code.Color = str(string(p.accent))
	base.Code.BackgroundColor = str(string(p.surface))
	base.CodeBlock.BackgroundColor = str(string(p.surface))
	base.CodeBlock.Color = str(string(p.text))
	base.Link.Color = str(string(p.link))
	base.LinkText.Color = str(string(p.link))
	base.LinkText.Underline = yes(true)
	base.Item.Color = str(string(p.accent))
	base.Enumeration.Color = str(string(p.accent))
	base.HorizontalRule.Color = str(string(p.border))
	base.BlockQuote.Color = str(string(p.muted))
	base.BlockQuote.Indent = new(uint)
	*base.BlockQuote.Indent = 1
	base.Table.Color = str(string(p.text))
	return base
}

// ---------------------------------------------------------------------------
// Entries

func (e *entry) render(width int, showThoughts bool) []string {
	if e.renderedOK && e.renderedWidth == width && e.renderedThoughts == showThoughts {
		return e.rendered
	}
	lines := e.renderLines(width, showThoughts)
	e.rendered = lines
	e.renderedWidth = width
	e.renderedThoughts = showThoughts
	e.renderedOK = true
	return lines
}

func (e *entry) invalidate() {
	e.renderedOK = false
}

func (e *entry) renderLines(width int, showThoughts bool) []string {
	width = max(8, width)
	switch e.kind {
	case entryUser:
		return renderUserMessage(e.text, width)
	case entryAssistant:
		md := renderMarkdown(e.text, width-4)
		lines := strings.Split(md, "\n")
		out := make([]string, 0, len(lines)+1)
		for _, line := range lines {
			if line == "" {
				out = append(out, "")
				continue
			}
			out = append(out, "  "+line)
		}
		out = append(out, "")
		return out
	case entryThinking:
		if !showThoughts || strings.TrimSpace(e.text) == "" {
			return nil
		}
		label := "Thought"
		if e.meta != "" {
			label += " for " + e.meta
		}
		if summary := e.activity.summary(); summary != "" {
			label += ", " + summary
		} else {
			lineCount := strings.Count(strings.TrimSpace(e.text), "\n") + 1
			noun := "lines"
			if lineCount == 1 {
				noun = "line"
			}
			label += fmt.Sprintf(" (%d %s)", lineCount, noun)
		}
		if e.expanded {
			out := []string{appendHint("  "+brandStyle.Render("▾ "+label), "Ctrl+O to collapse", width)}
			out = append(out, outputLines(e.text, width, false, 120)...)
			return out
		}
		row := "  " + brandStyle.Render("▸ "+label)
		return []string{appendHint(row, "Ctrl+O to expand", width)}
	case entryTool:
		return renderToolEntry(e, width)
	case entryError:
		out := []string{}
		for i, line := range wrapCells(e.text, width-4) {
			var prefix string
			if i == 0 {
				prefix = "  " + errorStyle.Render("✗ ")
			} else {
				prefix = "    "
			}
			out = append(out, prefix+errorStyle.Render(line))
		}
		return append(out, "")
	case entryReceipt:
		return []string{"  " + dimStyle.Render(e.text), ""}
	case entryRaw:
		out := make([]string, 0, len(e.lines)+1)
		for _, line := range e.lines {
			for _, wrapped := range wrapCells(line, width) {
				out = append(out, fitLine(wrapped, width))
			}
		}
		return append(out, "")
	default:
		out := []string{}
		for i, line := range wrapCells(e.text, width-4) {
			var prefix string
			if i == 0 {
				prefix = "  " + brandStyle.Render("• ")
			} else {
				prefix = "    "
			}
			out = append(out, prefix+mutedStyle.Render(line))
		}
		return append(out, "")
	}
}

func renderUserMessage(text string, width int) []string {
	text = sanitizeOutput(text)
	inner := max(4, width-4)
	wrapped := wrapCells(text, inner)
	out := make([]string, 0, len(wrapped)+1)
	for i, line := range wrapped {
		if i == 0 {
			line = "❯ " + line
		} else {
			line = "  " + line
		}
		line = fitLine(line, width-1)
		padding := spaces(max(0, width-lipgloss.Width(line)))
		if i == 0 {
			out = append(out, userPrefixStyle.Render("❯ ")+userTextStyle.Render(strings.TrimPrefix(line, "❯ ")+padding))
		} else {
			out = append(out, userTextStyle.Render(line+padding))
		}
	}
	return append(out, "")
}

func renderToolEntry(e *entry, width int) []string {
	var (
		icon      string
		iconStyle lipgloss.Style
	)
	switch {
	case e.running:
		icon, iconStyle = "◌", brandStyle
	case e.isError:
		icon, iconStyle = "✗", errorStyle
	default:
		icon, iconStyle = "✓", successStyle
	}
	row := "  " + iconStyle.Render(icon) + " " + infoStyle.Render(oneLine(e.title))
	if e.detail != "" {
		row += mutedStyle.Render(" · " + oneLine(e.detail))
	}
	if e.meta != "" {
		row += dimStyle.Render(" (" + e.meta + ")")
	}
	if e.running && e.text != "" {
		lines := outputLines(e.text, width, false, 200)
		return append([]string{fitLine(row, width)}, lines[max(0, len(lines)-5):]...)
	}
	expandable := !e.running && strings.TrimSpace(e.text) != ""
	if e.expanded {
		row = appendHint(row, "Ctrl+O to collapse", width)
		out := []string{row}
		out = append(out, outputLines(e.text, width, e.isError, 200)...)
		return out
	}
	if expandable {
		row = appendHint(row, "Ctrl+O to expand", width)
	} else {
		row = fitLine(row, width)
	}
	out := []string{row}
	if e.isError && e.text != "" {
		for i, line := range wrapCells(e.text, width-6) {
			if i >= 2 {
				out = append(out, "    "+dimStyle.Render("… (Ctrl+O to expand)"))
				break
			}
			out = append(out, "    "+errorStyle.Render(line))
		}
	}
	return append(out, "")
}

func appendHint(row, hint string, width int) string {
	styledHint := dimStyle.Render(" (" + hint + ")")
	room := width - lipgloss.Width(styledHint)
	if room < 16 {
		return fitLine(row, width)
	}
	return truncateCells(row, room-1) + " " + styledHint
}

func isUnifiedDiffText(text string) bool {
	return strings.Contains(text, "\n@@ ") || strings.HasPrefix(text, "diff --git ") ||
		(strings.Contains(text, "--- ") && strings.Contains(text, "+++ "))
}

func styleDiffLine(line string, fallback lipgloss.Style) string {
	switch {
	case strings.HasPrefix(line, "diff --git "), strings.HasPrefix(line, "--- "), strings.HasPrefix(line, "+++ "):
		return brandStyle.Render(line)
	case strings.HasPrefix(line, "@@ "):
		return infoStyle.Render(line)
	case strings.HasPrefix(line, "+"):
		return successStyle.Render(line)
	case strings.HasPrefix(line, "-"):
		return errorStyle.Render(line)
	default:
		return fallback.Render(line)
	}
}

func outputLines(text string, width int, isError bool, limit int) []string {
	var out []string
	style := mutedStyle
	if isError {
		style = errorStyle
	}
	clean := sanitizeOutput(text)
	colorDiff := !isError && isUnifiedDiffText(clean)
	for _, raw := range strings.Split(clean, "\n") {
		for _, line := range wrapCells(raw, max(8, width-4)) {
			if len(out) >= limit {
				out = append(out, "    "+dimStyle.Render("… (truncated)"))
				return out
			}
			if colorDiff {
				out = append(out, "    "+styleDiffLine(line, style))
			} else {
				out = append(out, "    "+style.Render(line))
			}
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Misc

func versionString() string {
	return version.Version
}

func usageReceipt(started time.Time, usage protocol.Usage) string {
	elapsed := time.Since(started)
	tokens := usage.InputTokens + usage.OutputTokens
	parts := []string{fmt.Sprintf("%.1fs", elapsed.Seconds())}
	if tokens > 0 {
		parts = append(parts, formatCompact(tokens)+" tok")
	}
	if usage.CostUSD > 0 {
		parts = append(parts, fmt.Sprintf("$%.4f", usage.CostUSD))
	}
	return strings.Join(parts, " · ")
}

func profileThinking(prof config.ProviderProfile) string {
	if prof.ReasoningEffort == "" || prof.ReasoningEffort == "off" {
		return ""
	}
	return prof.ReasoningEffort
}

func providerKind(rt *runtime.Runtime, provider string) config.ProviderType {
	if prof, ok := rt.Config.Profiles[provider]; ok && prof.Provider != "" {
		return prof.Provider
	}
	return config.ProviderType(provider)
}
