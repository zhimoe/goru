package tui

import (
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

const (
	historyMaxEntries = 10000
	historyMaxBytes   = 2 << 20
)

type historyRecord struct {
	Text string    `json:"text"`
	Time time.Time `json:"time"`
}

// historyFilePath keeps input history per workspace under the data directory.
func historyFilePath(rtDataDir string, workspace string) string {
	sum := sha256.Sum256([]byte(workspace))
	return filepath.Join(rtDataDir, "history", fmt.Sprintf("%x.jsonl", sum))
}

func sensitiveHistoryLine(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	for _, marker := range []string{"sk-", "Bearer ", "ghp_", "github_pat_", "AKIA", "-----BEGIN "} {
		if strings.Contains(trimmed, marker) {
			return true
		}
	}
	return false
}

func loadHistoryFile(path string) []string {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if len(data) > historyMaxBytes*2 {
		data = data[len(data)-historyMaxBytes*2:]
		if idx := strings.IndexByte(string(data), '\n'); idx >= 0 {
			data = data[idx+1:]
		}
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec historyRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			// Tolerate older plain-text lines.
			out = append(out, line)
			continue
		}
		if rec.Text != "" {
			out = append(out, rec.Text)
		}
	}
	if len(out) > historyMaxEntries {
		out = out[len(out)-historyMaxEntries:]
	}
	return out
}

func saveHistoryEntry(path, text string) {
	if path == "" || sensitiveHistoryLine(text) {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	rec, err := json.Marshal(historyRecord{Text: text, Time: time.Now().UTC()})
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(rec, '\n'))
	_ = f.Close()
	_ = os.Chmod(path, 0o600)
}

// trimHistoryFile drops the oldest records once the file exceeds its limits.
func trimHistoryFile(path string) {
	if path == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() <= historyMaxBytes {
		return
	}
	entries := loadHistoryFile(path)
	if len(entries) > historyMaxEntries {
		entries = entries[len(entries)-historyMaxEntries:]
	}
	var b strings.Builder
	for _, text := range entries {
		rec, err := json.Marshal(historyRecord{Text: text, Time: time.Now().UTC()})
		if err != nil {
			continue
		}
		b.Write(rec)
		b.WriteByte('\n')
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

type historySearchState struct {
	draft   string
	query   string
	matches []string
	index   int
}

func (m *model) openHistorySearch() {
	state := &historySearchState{draft: m.input.Value()}
	// Newest entries first so Ctrl+R walks backwards through time.
	seen := make(map[string]bool)
	for i := len(m.history) - 1; i >= 0; i-- {
		if text := m.history[i]; !seen[text] {
			seen[text] = true
			state.matches = append(state.matches, text)
		}
	}
	m.historySearch = state
	m.updateHistoryMatches()
}

func (m *model) updateHistoryMatches() {
	s := m.historySearch
	if s == nil {
		return
	}
	q := strings.ToLower(strings.TrimSpace(s.query))
	seen := make(map[string]bool)
	var matches []string
	for i := len(m.history) - 1; i >= 0; i-- {
		text := m.history[i]
		if seen[text] {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(text), q) {
			continue
		}
		seen[text] = true
		matches = append(matches, text)
		if len(matches) >= 100 {
			break
		}
	}
	s.matches = matches
	if s.index >= len(matches) {
		s.index = 0
	}
}

func (m *model) handleHistorySearch(msg tea.Msg) (tea.Model, tea.Cmd) {
	s := m.historySearch
	if s == nil {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.PasteMsg:
		s.query += msg.Content
		m.updateHistoryMatches()
		return m, nil
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "ctrl+c":
			m.historySearch = nil
			return m, nil
		case "enter":
			if len(s.matches) > 0 {
				m.input.SetValue(s.matches[min(s.index, len(s.matches)-1)])
				m.historyIdx = len(m.history)
				m.updateAutocomplete()
				m.layout()
			}
			m.historySearch = nil
			return m, nil
		case "ctrl+r", "up":
			if len(s.matches) > 0 {
				s.index = (s.index + 1) % len(s.matches)
			}
			return m, nil
		case "down":
			if len(s.matches) > 0 {
				s.index = (s.index - 1 + len(s.matches)) % len(s.matches)
			}
			return m, nil
		case "backspace":
			if s.query != "" {
				_, size := utf8.DecodeLastRuneInString(s.query)
				s.query = s.query[:len(s.query)-size]
				s.index = 0
				m.updateHistoryMatches()
			}
			return m, nil
		case "ctrl+u":
			s.query = ""
			s.index = 0
			m.updateHistoryMatches()
			return m, nil
		}
		if msg.Text != "" {
			s.query += msg.Text
			s.index = 0
			m.updateHistoryMatches()
		}
	}
	return m, nil
}

func (m *model) historySearchView(width, height int) []string {
	s := m.historySearch
	if s == nil {
		return nil
	}
	panelWidth := min(max(40, width-4), 100)
	inner := max(12, panelWidth-6)
	lines := []string{
		"  " + brandStyle.Render("History search (Ctrl+R)"),
		"",
		"  " + dimStyle.Render("Query: ") + textStyle.Render(s.query),
		"",
	}
	maxRows := max(3, height-6)
	start := 0
	if s.index >= maxRows {
		start = s.index - maxRows + 1
	}
	end := min(len(s.matches), start+maxRows)
	if len(s.matches) == 0 {
		lines = append(lines, "  "+mutedStyle.Render("no matching history entries"))
	}
	for i := start; i < end; i++ {
		text := truncateCells(oneLine(s.matches[i]), inner-4)
		if i == s.index {
			lines = append(lines, selectedRowStyle.Render("▸ "+padCells(text, inner)))
		} else {
			lines = append(lines, mutedStyle.Render("  "+text))
		}
	}
	lines = append(lines, "", dimStyle.Render("  type to filter · Ctrl+R/↑ older · ↓ newer · Enter use · Esc cancel"))
	return lines
}
