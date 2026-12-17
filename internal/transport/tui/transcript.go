package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type transcriptState struct {
	entries    []entry
	lines      []string
	entryLines []int
	userLines  []int
	top        int
	width      int
	searching  bool
	query      string
	matches    []int
	matchIdx   int
}

func (m *model) cmdTranscript() {
	snapshot := make([]entry, len(m.entries))
	copy(snapshot, m.entries)
	state := &transcriptState{entries: snapshot, width: m.contentWidth()}
	state.rebuild(m.rt.Config.ShowThoughts)
	// Open at the latest content while preserving a frozen snapshot.
	state.top = max(0, len(state.lines)-max(1, m.bodyHeight()-2))
	m.transcript = state
}

func (t *transcriptState) rebuild(showThoughts bool) {
	t.lines = nil
	t.entryLines = make([]int, len(t.entries))
	t.userLines = nil
	var segment []entry
	var segmentStart []int
	flush := func() {
		if len(segment) == 0 {
			return
		}
		rendered := renderEntries(segment, t.width, showThoughts)
		base := len(t.lines)
		for i, idx := range segmentStart {
			t.entryLines[idx] = base
			_ = i
		}
		if len(t.lines) > 0 {
			t.lines = append(t.lines, "")
		}
		t.lines = append(t.lines, rendered...)
		segment = segment[:0]
		segmentStart = segmentStart[:0]
	}
	for i, e := range t.entries {
		if e.kind == entryUser {
			flush()
			if len(t.lines) > 0 {
				t.lines = append(t.lines, "")
			}
			t.userLines = append(t.userLines, len(t.lines))
		}
		segment = append(segment, e)
		segmentStart = append(segmentStart, i)
	}
	flush()
}

func (m *model) handleTranscript(msg tea.Msg) (tea.Model, tea.Cmd) {
	t := m.transcript
	if t == nil {
		return m, nil
	}
	page := max(1, m.bodyHeight()-2)
	clamp := func() {
		maxTop := max(0, len(t.lines)-page)
		if t.top < 0 {
			t.top = 0
		}
		if t.top > maxTop {
			t.top = maxTop
		}
	}
	if t.searching {
		switch msg := msg.(type) {
		case tea.PasteMsg:
			t.query += msg.Content
			return m, nil
		case tea.KeyPressMsg:
			switch msg.String() {
			case "esc", "ctrl+c":
				t.searching = false
				t.query = ""
				t.matches = nil
				return m, nil
			case "enter":
				query := strings.TrimSpace(t.query)
				t.searching = false
				t.matches = t.findMatches(query)
				t.matchIdx = 0
				if len(t.matches) > 0 {
					t.top = max(0, t.matches[0]-1)
					clamp()
				}
				return m, nil
			case "backspace":
				if t.query != "" {
					runes := []rune(t.query)
					t.query = string(runes[:len(runes)-1])
				}
				return m, nil
			}
			if msg.Text != "" {
				t.query += msg.Text
			}
			return m, nil
		}
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.PasteMsg:
		return m, nil
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "q", "ctrl+c":
			m.transcript = nil
			return m, nil
		case "pgup":
			t.top -= page
		case "pgdown", " ":
			t.top += page
		case "up", "k":
			t.top--
		case "down", "j":
			t.top++
		case "home", "g":
			t.top = 0
		case "end", "G":
			t.top = len(t.lines)
		case "[":
			for i := len(t.userLines) - 1; i >= 0; i-- {
				if t.userLines[i] < t.top {
					t.top = t.userLines[i]
					break
				}
			}
		case "]":
			for _, line := range t.userLines {
				if line > t.top {
					t.top = line
					break
				}
			}
		case "/":
			t.searching = true
			t.query = ""
			t.matches = nil
			return m, nil
		case "n":
			if len(t.matches) > 0 {
				t.matchIdx = (t.matchIdx + 1) % len(t.matches)
				t.top = max(0, t.matches[t.matchIdx]-1)
			}
		case "c":
			end := min(len(t.lines), t.top+page)
			text := strings.Join(t.lines[t.top:end], "\n")
			if strings.TrimSpace(text) != "" {
				return m, copyNative(text)
			}
			return m, m.showToast("Nothing to copy", true)
		}
	}
	clamp()
	return m, nil
}

func (t *transcriptState) findMatches(query string) []int {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	terms := strings.Fields(query)
	var out []int
	for i, e := range t.entries {
		haystack := strings.ToLower(e.text + " " + e.title + " " + e.detail)
		ok := true
		for _, term := range terms {
			if !strings.Contains(haystack, term) {
				ok = false
				break
			}
		}
		if ok {
			line := t.entryLines[i]
			if len(out) == 0 || out[len(out)-1] != line {
				out = append(out, line)
			}
		}
	}
	return out
}

func (m *model) transcriptView(width, height int) []string {
	t := m.transcript
	if t == nil {
		return nil
	}
	if t.width != width {
		t.width = width
		t.rebuild(m.rt.Config.ShowThoughts)
	}
	page := max(1, height-2)
	maxTop := max(0, len(t.lines)-page)
	if t.top > maxTop {
		t.top = maxTop
	}
	if t.top < 0 {
		t.top = 0
	}
	header := "  " + brandStyle.Render("Transcript (frozen)")
	if t.searching {
		header += mutedStyle.Render("  · Search: ") + textStyle.Render(t.query)
	} else if len(t.matches) > 0 {
		header += mutedStyle.Render(fmt.Sprintf("  · match %d/%d", t.matchIdx+1, len(t.matches)))
	}
	lines := []string{header, ""}
	end := min(len(t.lines), t.top+page-2)
	for i := t.top; i < end; i++ {
		lines = append(lines, "  "+fitLine(t.lines[i], max(1, width-2)))
	}
	for len(lines) < height-1 {
		lines = append(lines, "")
	}
	footer := "  " + dimStyle.Render(fmt.Sprintf("lines %d-%d of %d · [/] user · PgUp/PgDn · / search · c copy · Esc close", t.top+1, max(t.top+1, end), len(t.lines)))
	if t.searching {
		footer = "  " + dimStyle.Render("type query · Enter search · Esc cancel")
	}
	lines = append(lines[:max(0, min(len(lines), height-1))], fitLine(footer, width))
	return lines
}
