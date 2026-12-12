package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
)

func TestSelectionExtractsCells(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	m.width, m.height = 40, 20
	m.layout()
	m.vp.SetContent("alpha beta\n中文🙂 gamma\nlast line")
	m.vp.GotoTop()
	m.selection = &selectionState{
		anchor: cellPos{line: 0, col: 6},
		head:   cellPos{line: 1, col: 4},
	}
	if got := m.selectedText(); got != "beta\n中文🙂" {
		t.Fatalf("selected text = %q", got)
	}
}

func TestHighlightCellsPreservesANSI(t *testing.T) {
	line := "\x1b[31mhello\x1b[0m world"
	out := highlightCells(line, 0, 10)
	if xansi.Strip(out) != xansi.Strip(line) {
		t.Fatalf("highlight changed text: %q", out)
	}
	if !strings.Contains(out, "\x1b[7m") || !strings.Contains(out, "\x1b[27m") {
		t.Fatalf("missing reverse markers: %q", out)
	}
	// The color reset inside the selection must not cancel reverse video.
	if !strings.Contains(out, "\x1b[0m\x1b[7m") {
		t.Fatalf("reverse not restored after SGR reset: %q", out)
	}
	if got := cellsText("\x1b[32mabc\x1b[0m def", 1, 5); got != "bc de" {
		t.Fatalf("cellsText = %q", got)
	}
}

func TestMouseDragSelectionCopy(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	m.width, m.height = 60, 20
	m.layout()
	m.vp.SetContent("hello world\nsecond line")
	m.vp.GotoTop()

	m.handleMouse(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if m.selection == nil || !m.selection.dragging {
		t.Fatalf("selection not started: %+v", m.selection)
	}
	m.handleMouse(tea.MouseMotionMsg{X: 4, Y: 0, Button: tea.MouseLeft})
	m.handleMouse(tea.MouseReleaseMsg{X: 4, Y: 0, Button: tea.MouseLeft})
	if m.selection == nil || m.selection.dragging {
		t.Fatalf("selection not finalized: %+v", m.selection)
	}
	if got := m.selectedText(); got != "hello" {
		t.Fatalf("selected = %q", got)
	}
	m.handleMouse(tea.MouseWheelMsg{X: 0, Y: 0, Button: tea.MouseWheelDown})
	if m.selection != nil {
		t.Fatal("wheel did not clear selection")
	}
}
