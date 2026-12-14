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

func TestCopyToastIsTransientAndNotTranscript(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	before := len(m.entries)
	m.Update(copiedMsg{chars: 12})
	if len(m.entries) != before {
		t.Fatalf("copy notice entered the transcript: %+v", m.entries[before:])
	}
	if m.toast != "Copied 12 chars to clipboard" {
		t.Fatalf("toast = %q", m.toast)
	}
	view := xansi.Strip(m.View().Content)
	if !strings.Contains(view, "Copied 12 chars to clipboard") {
		t.Fatalf("toast missing from view:\n%s", view)
	}

	stale := m.toastID
	m.showToast("second toast", false)
	m.Update(toastExpiredMsg{id: stale})
	if m.toast != "second toast" {
		t.Fatalf("stale toast timer cleared a newer toast: %q", m.toast)
	}

	m.Update(toastExpiredMsg{id: m.toastID})
	if m.toast != "" {
		t.Fatalf("toast did not expire: %q", m.toast)
	}
	if view := xansi.Strip(m.View().Content); strings.Contains(view, "second toast") {
		t.Fatalf("expired toast still rendered:\n%s", view)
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
