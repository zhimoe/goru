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
	kind       entryKind
	text       string
	title      string
	detail     string
	meta       string
	durationMS int64
	messageID  string
	lines      []string
	isError    bool
	running    bool
	expanded   bool
	activity   activityCounts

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
	title := brandStyle.Render("◆ mote") + dimStyle.Render(" · v"+versionString())
	const slogan = "Go-native agent kernel"
	subtitle := "Terminal coding agent · workspace-scoped tools · approval-gated actions"

	var out []string
	out = append(out, rule)
	if 2+lipgloss.Width(title)+3+lipgloss.Width(slogan) <= bw {
		out = append(out, "  "+title+mutedStyle.Render("  —  "+slogan))
	} else {
		out = append(out, "  "+title)
		for _, line := range wrapCells(slogan, bw-4) {
			out = append(out, "    "+mutedStyle.Render(line))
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
			// Keep Chroma code colors in the same truecolor space as the palette.
			glamour.WithChromaFormatter("terminal16m"),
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
	base.CodeBlock.Chroma = &ansi.Chroma{
		Text:                ansi.StylePrimitive{Color: str(p.text)},
		Error:               ansi.StylePrimitive{Color: str(p.error)},
		Comment:             ansi.StylePrimitive{Color: str(p.codeComment)},
		CommentPreproc:      ansi.StylePrimitive{Color: str(p.codeKeyword)},
		Keyword:             ansi.StylePrimitive{Color: str(p.codeKeyword)},
		KeywordReserved:     ansi.StylePrimitive{Color: str(p.codeKeyword)},
		KeywordNamespace:    ansi.StylePrimitive{Color: str(p.codeKeyword)},
		KeywordType:         ansi.StylePrimitive{Color: str(p.codeType)},
		Operator:            ansi.StylePrimitive{Color: str(p.text)},
		Punctuation:         ansi.StylePrimitive{Color: str(p.text)},
		Name:                ansi.StylePrimitive{Color: str(p.codeVariable)},
		NameBuiltin:         ansi.StylePrimitive{Color: str(p.codeFunction)},
		NameTag:             ansi.StylePrimitive{Color: str(p.codeKeyword)},
		NameAttribute:       ansi.StylePrimitive{Color: str(p.codeVariable)},
		NameClass:           ansi.StylePrimitive{Color: str(p.codeType)},
		NameConstant:        ansi.StylePrimitive{Color: str(p.codeType)},
		NameDecorator:       ansi.StylePrimitive{Color: str(p.codeFunction)},
		NameFunction:        ansi.StylePrimitive{Color: str(p.codeFunction)},
		LiteralNumber:       ansi.StylePrimitive{Color: str(p.codeType)},
		LiteralString:       ansi.StylePrimitive{Color: str(p.codeString)},
		LiteralStringEscape: ansi.StylePrimitive{Color: str(p.codeKeyword)},
		GenericDeleted:      ansi.StylePrimitive{Color: str(p.error)},
		GenericInserted:     ansi.StylePrimitive{Color: str(p.success)},
		GenericEmph:         ansi.StylePrimitive{Color: str(p.text), Italic: yes(true)},
		GenericStrong:       ansi.StylePrimitive{Color: str(p.text), Bold: yes(true)},
	}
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
		arrow := "▸"
		if e.expanded {
			arrow = "▾"
		}
		base := "  " + thoughtStyle.Render(arrow+" "+label)
		if e.expanded {
			out := []string{appendHint(base, "Ctrl+O to collapse", width)}
			out = append(out, blockLines(e.text, width, 2, mutedStyle, borderStyle, false, 120)...)
			return out
		}
		const hint = "Ctrl+O to expand"
		hintWidth := lipgloss.Width(dimStyle.Render(" (" + hint + ")"))
		if preview := thoughtPreview(e.text); preview != "" {
			room := width - lipgloss.Width(base) - hintWidth - 5
			if room >= 12 {
				base += dimStyle.Render(" · ") + mutedStyle.Render(truncateCells(preview, room))
			}
		}
		return []string{appendHint(base, hint, width)}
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
			out = append(out, userPrefixStyle.Render("❯ ")+userTextStyle.Render(line))
		} else {
			out = append(out, "  "+userTextStyle.Render(line))
		}
	}
	return append(out, "")
}

type toolCategory int

const (
	toolOther toolCategory = iota
	toolExplore
	toolCommand
	toolEdit
)

func toolCategoryOf(name string) toolCategory {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "read_file", "read", "grep", "glob", "list_dir", "list_directory", "find":
		return toolExplore
	case "run_command", "bash", "write_stdin", "bash_output", "kill_shell", "shell":
		return toolCommand
	case "write_file", "edit_file", "apply_patch", "delete_file", "move_file", "write", "edit":
		return toolEdit
	default:
		return toolOther
	}
}

func isGroupableTool(e *entry) bool {
	return e.kind == entryTool && !e.isError && toolCategoryOf(e.title) != toolOther
}

// toolGroupRun returns the contiguous run of same-category tools around idx.
func toolGroupRun(entries []entry, idx int) (int, int) {
	if idx < 0 || idx >= len(entries) || !isGroupableTool(&entries[idx]) {
		return idx, idx
	}
	cat := toolCategoryOf(entries[idx].title)
	start := idx
	for start > 0 && isGroupableTool(&entries[start-1]) && toolCategoryOf(entries[start-1].title) == cat {
		start--
	}
	end := idx + 1
	for end < len(entries) && isGroupableTool(&entries[end]) && toolCategoryOf(entries[end].title) == cat {
		end++
	}
	return start, end
}

func toolGroupCollapsible(entries []entry) bool {
	for i := range entries {
		if canCollapse(&entries[i]) {
			return true
		}
	}
	return false
}

func toolGroupExpanded(entries []entry) bool {
	for i := range entries {
		if entries[i].expanded {
			return true
		}
	}
	return false
}

// renderEntries renders the transcript, grouping consecutive tool calls of the
// same kind into compact niya-style activity rows that expand on demand.
func renderEntries(entries []entry, width int, showThoughts bool) []string {
	var out []string
	for i := 0; i < len(entries); {
		if isGroupableTool(&entries[i]) {
			_, end := toolGroupRun(entries, i)
			group := make([]*entry, 0, end-i)
			for k := i; k < end; k++ {
				group = append(group, &entries[k])
			}
			out = append(out, renderToolGroup(group, width)...)
			i = end
			continue
		}
		out = append(out, entries[i].render(width, showThoughts)...)
		i++
	}
	return out
}

func toolEntryIcon(e *entry) (string, lipgloss.Style) {
	switch {
	case e.running:
		return "◌", brandStyle
	case e.isError:
		return "✗", errorStyle
	default:
		return "✓", successStyle
	}
}

func counted(n int, singular, plural string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, plural)
}

func groupDurationMS(group []*entry) int64 {
	var total int64
	for _, e := range group {
		total += e.durationMS
	}
	return total
}

func toolGroupSummary(group []*entry, cat toolCategory, running bool) string {
	if running {
		label := "Running tool…"
		preview := ""
		for _, e := range group {
			if e.running && strings.TrimSpace(e.detail) != "" {
				preview = oneLine(e.detail)
				break
			}
		}
		switch cat {
		case toolExplore:
			label = "Exploring…"
		case toolCommand:
			label = "Running command…"
		case toolEdit:
			label = "Editing files…"
		}
		row := brandStyle.Render("◌") + " " + toolStyle.Render(label)
		if preview != "" {
			row += mutedStyle.Render(" (" + truncateCells(preview, 48) + ")")
		}
		return row
	}
	files := map[string]struct{}{}
	unknownFiles := 0
	searches, listings, commands := 0, 0, 0
	var previews []string
	addPreview := func(s string) {
		s = truncateCells(oneLine(s), 44)
		if s == "" || len(previews) >= 2 {
			return
		}
		for _, p := range previews {
			if p == s {
				return
			}
		}
		previews = append(previews, s)
	}
	for _, e := range group {
		name := strings.ToLower(strings.TrimSpace(e.title))
		detail := oneLine(e.detail)
		switch name {
		case "grep":
			searches++
			addPreview(detail)
		case "glob", "find", "list_dir", "list_directory":
			listings++
			addPreview(detail)
		case "read_file", "read", "write_file", "edit_file", "delete_file", "move_file", "apply_patch", "write", "edit":
			if detail == "" {
				unknownFiles++
			} else if _, ok := files[detail]; !ok {
				files[detail] = struct{}{}
				path := detail
				if idx := strings.Index(path, " → "); idx >= 0 {
					path = path[:idx]
				}
				addPreview(filepath.Base(filepath.FromSlash(path)))
			}
		case "run_command", "bash", "write_stdin", "bash_output", "kill_shell", "shell":
			commands++
			addPreview(detail)
		}
	}
	fileCount := len(files) + unknownFiles
	var parts []string
	if cat == toolCommand {
		if commands > 0 {
			parts = append(parts, counted(commands, "command", "commands"))
		}
	} else {
		if fileCount > 0 {
			parts = append(parts, counted(fileCount, "file", "files"))
		}
		if searches > 0 {
			parts = append(parts, counted(searches, "search", "searches"))
		}
		if listings > 0 {
			parts = append(parts, counted(listings, "listing", "listings"))
		}
	}
	label := "Explored"
	switch cat {
	case toolCommand:
		label = "Ran"
	case toolEdit:
		label = "Edited"
	}
	row := successStyle.Render("✓") + " " + toolStyle.Render(label)
	if len(parts) > 0 {
		row += " " + textStyle.Render(strings.Join(parts, ", "))
	}
	if len(previews) > 0 {
		row += mutedStyle.Render(" (" + strings.Join(previews, ", ") + ")")
	}
	if total := groupDurationMS(group); total > 0 {
		row += dimStyle.Render(" · " + formatDuration(time.Duration(total)*time.Millisecond))
	}
	return row
}

func renderToolGroup(group []*entry, width int) []string {
	if len(group) == 0 {
		return nil
	}
	cat := toolCategoryOf(group[0].title)
	anyRunning, expandable, expanded := false, false, false
	for _, e := range group {
		if e.running {
			anyRunning = true
		}
		if canCollapse(e) {
			expandable = true
		}
		if e.expanded {
			expanded = true
		}
	}
	row := "  " + toolGroupSummary(group, cat, anyRunning)
	if expandable {
		hint := "Ctrl+O to expand"
		if expanded {
			hint = "Ctrl+O to collapse"
		}
		row = appendHint(row, hint, width)
	} else {
		row = fitLine(row, width)
	}
	out := []string{row}
	if expanded {
		for _, e := range group {
			out = append(out, renderToolGroupItem(e, width)...)
		}
		return out
	}
	// Keep live output from a running tool visible under the summary.
	for _, e := range group {
		if e.running && strings.TrimSpace(e.text) != "" {
			out = append(out, tailBlockLines(e.text, width, 4, 4)...)
		}
	}
	return out
}

func renderToolGroupItem(e *entry, width int) []string {
	icon, iconStyle := toolEntryIcon(e)
	row := "    " + iconStyle.Render(icon) + " " + toolStyle.Render(oneLine(e.title))
	if e.detail != "" {
		row += mutedStyle.Render(" · " + oneLine(e.detail))
	}
	if e.meta != "" {
		row += dimStyle.Render(" (" + e.meta + ")")
	}
	out := []string{fitLine(row, width)}
	if strings.TrimSpace(e.text) != "" {
		out = append(out, outputLines(e.text, width, e.isError, 24)...)
	}
	return out
}

func renderToolEntry(e *entry, width int) []string {
	icon, iconStyle := toolEntryIcon(e)
	row := "  " + iconStyle.Render(icon) + " " + toolStyle.Render(oneLine(e.title))
	if e.detail != "" {
		row += mutedStyle.Render(" · " + oneLine(e.detail))
	}
	if e.meta != "" {
		row += dimStyle.Render(" (" + e.meta + ")")
	}
	if e.running {
		out := []string{fitLine(row, width)}
		if strings.TrimSpace(e.text) != "" {
			out = append(out, tailBlockLines(e.text, width, 4, 5)...)
		}
		return out
	}
	expandable := strings.TrimSpace(e.text) != ""
	if e.expanded {
		row = appendHint(row, "Ctrl+O to collapse", width)
		out := []string{row}
		out = append(out, outputLines(e.text, width, e.isError, 120)...)
		return out
	}
	if expandable {
		row = appendHint(row, "Ctrl+O to expand", width)
	} else {
		row = fitLine(row, width)
	}
	out := []string{row}
	if e.isError && e.text != "" {
		lines := outputLines(e.text, width, true, 2)
		out = append(out, lines...)
		if total := len(outputLines(e.text, width, true, 0)); total > len(lines) {
			out = append(out, "    "+errorStyle.Render("│ ")+dimStyle.Render("… (Ctrl+O to expand)"))
		}
	}
	return out
}

func thoughtPreview(text string) string {
	clean := strings.TrimSpace(sanitizeOutput(text))
	if clean == "" {
		return ""
	}
	return truncateCells(oneLine(lastRunes(clean, 400)), 160)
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
		return diffAddStyle.Render(line)
	case strings.HasPrefix(line, "-"):
		return diffDelStyle.Render(line)
	default:
		return fallback.Render(line)
	}
}

// blockLines renders multi-line block content (thoughts, tool output) behind a
// subtle vertical rule so it reads as a block rather than a stack of rows.
func blockLines(text string, width, indent int, style, bar lipgloss.Style, colorDiff bool, limit int) []string {
	clean := sanitizeOutput(text)
	pad := spaces(indent)
	contentWidth := max(8, width-indent-2)
	var all []string
	for _, raw := range strings.Split(clean, "\n") {
		all = append(all, wrapCells(raw, contentWidth)...)
	}
	for len(all) > 0 && strings.TrimSpace(all[len(all)-1]) == "" {
		all = all[:len(all)-1]
	}
	if len(all) == 0 {
		return nil
	}
	shown := all
	if limit > 0 && len(all) > limit {
		shown = all[:limit]
	}
	out := make([]string, 0, len(shown)+1)
	for _, line := range shown {
		styled := ""
		if line != "" {
			if colorDiff {
				styled = styleDiffLine(line, style)
			} else {
				styled = style.Render(line)
			}
		}
		out = append(out, pad+bar.Render("│ ")+styled)
	}
	if len(all) > len(shown) {
		out = append(out, pad+bar.Render("│ ")+dimStyle.Render(fmt.Sprintf("… (%d more lines)", len(all)-len(shown))))
	}
	return out
}

func tailBlockLines(text string, width, indent, limit int) []string {
	clean := sanitizeOutput(text)
	pad := spaces(indent)
	contentWidth := max(8, width-indent-2)
	var all []string
	for _, raw := range strings.Split(clean, "\n") {
		all = append(all, wrapCells(raw, contentWidth)...)
	}
	for len(all) > 0 && strings.TrimSpace(all[len(all)-1]) == "" {
		all = all[:len(all)-1]
	}
	if len(all) == 0 {
		return nil
	}
	if limit > 0 && len(all) > limit {
		all = all[len(all)-limit:]
	}
	out := make([]string, 0, len(all))
	for _, line := range all {
		styled := ""
		if line != "" {
			styled = mutedStyle.Render(line)
		}
		out = append(out, pad+borderStyle.Render("│ ")+styled)
	}
	return out
}

func outputLines(text string, width int, isError bool, limit int) []string {
	clean := sanitizeOutput(text)
	colorDiff := !isError && isUnifiedDiffText(clean)
	style, bar := mutedStyle, borderStyle
	if isError {
		style, bar = errorStyle, errorStyle
	}
	return blockLines(clean, width, 4, style, bar, colorDiff, limit)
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
