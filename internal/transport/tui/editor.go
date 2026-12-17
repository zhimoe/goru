package tui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

type editorFinishedMsg struct {
	path     string
	original string
	err      error
}

// splitEditorCommand parses a simple editor command line supporting single
// and double quotes without invoking a shell.
func splitEditorCommand(raw string) ([]string, error) {
	var args []string
	var cur strings.Builder
	var quote rune
	inArg := false
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
				continue
			}
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote = r
			inArg = true
		case unicode.IsSpace(r):
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote in editor command")
	}
	if inArg {
		args = append(args, cur.String())
	}
	if len(args) == 0 {
		return nil, errors.New("editor command is empty")
	}
	return args, nil
}

func configuredEditor() string {
	if v := strings.TrimSpace(os.Getenv("VISUAL")); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("EDITOR"))
}

func (m *model) openExternalEditor() tea.Cmd {
	editor := configuredEditor()
	if editor == "" {
		return m.showToast("Set $VISUAL or $EDITOR to edit the draft externally", true)
	}
	argv, err := splitEditorCommand(editor)
	if err != nil {
		return m.showToast("Editor: "+err.Error(), true)
	}
	dir := filepath.Join(m.rt.Config.DataDir, "tmp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return m.showToast("Editor: "+err.Error(), true)
	}
	f, err := os.CreateTemp(dir, "draft-*.md")
	if err != nil {
		return m.showToast("Editor: "+err.Error(), true)
	}
	path := f.Name()
	_ = f.Chmod(0o600)
	original := m.input.Value()
	if _, err := f.WriteString(original); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return m.showToast("Editor: "+err.Error(), true)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return m.showToast("Editor: "+err.Error(), true)
	}
	cmd := exec.Command(argv[0], append(argv[1:], path)...)
	cmd.Env = os.Environ()
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return editorFinishedMsg{path: path, original: original, err: err}
	})
}

func (m *model) handleEditorFinished(msg editorFinishedMsg) (tea.Model, tea.Cmd) {
	defer os.Remove(msg.path)
	if msg.err != nil {
		m.appendError("External editor failed; draft kept: " + msg.err.Error())
		return m, nil
	}
	data, err := os.ReadFile(msg.path)
	if err != nil {
		m.appendError("External editor result unreadable; draft kept: " + err.Error())
		return m, nil
	}
	content := strings.ReplaceAll(string(data), "\r\n", "\n")
	content = strings.TrimRight(content, "\n")
	if content != msg.original {
		m.input.SetValue(content)
		m.historyIdx = len(m.history)
		m.historyDraft = ""
		m.updateAutocomplete()
		m.layout()
	}
	return m, m.showToast("Draft updated from external editor", false)
}
