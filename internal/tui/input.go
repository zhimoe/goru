package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zhimoe/aglet/internal/textutil"
)

func (m *Model) resetInput() {
	m.ta.Reset()
	m.historyIndex = len(m.inputHistory)
	m.draft = ""
}

func (m *Model) rememberInput(text string) {
	if n := len(m.inputHistory); text != "" && (n == 0 || m.inputHistory[n-1] != text) {
		m.inputHistory = append(m.inputHistory, text)
	}
	m.resetInput()
}

func (m *Model) recallInput(key string) bool {
	if len(m.inputHistory) == 0 {
		return false
	}
	value := m.ta.Value()
	if key == "up" {
		if m.ta.Line() > 0 || m.historyIndex == 0 {
			return false
		}
		if m.historyIndex == len(m.inputHistory) {
			m.draft = value
		}
		m.historyIndex--
	} else {
		if m.ta.Line() < strings.Count(value, "\n") || m.historyIndex == len(m.inputHistory) {
			return false
		}
		m.historyIndex++
	}
	if m.historyIndex == len(m.inputHistory) {
		m.ta.SetValue(m.draft)
	} else {
		m.ta.SetValue(m.inputHistory[m.historyIndex])
	}
	m.ta.CursorEnd()
	return true
}

var slashUsage = []string{
	"/agents", "/clear", "/commands", "/diff", "/exit", "/help", "/image <path>|--clear",
	"/mcp [reload]", "/mode <name>", "/model [name]", "/new", "/permissions [reset [tool]]",
	"/plan [task]", "/quit", "/resume <id>", "/review", "/sessions", "/skills", "/status", "/tools",
}

func commandNames() []string {
	names := make([]string, 0, len(slashUsage))
	for _, usage := range slashUsage {
		name, _, _ := strings.Cut(usage, " ")
		names = append(names, name)
	}
	return names
}

func (m *Model) completeInput() {
	text := m.ta.Value()
	prefix, fragment := "", text
	if i := strings.LastIndexAny(text, " \t\n"); i >= 0 {
		prefix, fragment = text[:i+1], text[i+1:]
	}
	var candidates []string
	if prefix == "" && strings.HasPrefix(fragment, "/") {
		candidates = commandNames()
		if m.cfg.Runtime != nil {
			for _, custom := range m.cfg.Runtime.Commands() {
				candidates = append(candidates, "/"+custom.Name)
			}
		}
		candidates = slices.DeleteFunc(candidates, func(candidate string) bool { return !strings.HasPrefix(candidate, fragment) })
	} else {
		directory, filename := filepath.Split(fragment)
		searchDir := directory
		if !filepath.IsAbs(searchDir) {
			searchDir = filepath.Join(m.cfg.Workspace, directory)
		}
		entries, err := os.ReadDir(searchDir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), filename) && !strings.ContainsAny(entry.Name(), " \t\n") {
				candidate := directory + entry.Name()
				if entry.IsDir() {
					candidate += "/"
				}
				candidates = append(candidates, candidate)
			}
		}
	}
	if len(candidates) == 0 {
		return
	}
	slices.Sort(candidates)
	candidates = slices.Compact(candidates)
	completion := candidates[0]
	if len(candidates) > 1 {
		other := candidates[len(candidates)-1]
		end := 0
		for end < min(len(completion), len(other)) && completion[end] == other[end] {
			end++
		}
		completion = textutil.ClipBytes(completion, end, "")
	} else if !strings.HasSuffix(completion, "/") {
		completion += " "
	}
	m.ta.SetValue(prefix + completion)
	m.ta.CursorEnd()
}
