package tui

import (
	"strings"
	"time"
	"unicode/utf8"

	atotto "github.com/atotto/clipboard"
)

// nativePasteKeyGap bounds how quickly an Enter key must follow the previous
// text key for native Windows console paste detection. Conhost injects the
// whole paste as one input batch, while people pause before pressing Enter.
const nativePasteKeyGap = 80 * time.Millisecond

// nativePasteCacheTTL avoids re-reading and re-splitting the clipboard for
// every newline of a long multiline paste.
const nativePasteCacheTTL = 2 * time.Second

type nativePasteState struct {
	lastTextAt  time.Time
	skipLF      bool
	boundaries  []string
	clipAt      time.Time
	hasClipInfo bool
}

func readClipboardText() (string, error) {
	return atotto.ReadAll()
}

func (m *model) keyTime() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// clipboardBoundaries returns the normalized text before every line break in
// raw clipboard text. CRLF and CR line endings become a plain "\n" in the
// normalized prefix.
func clipboardBoundaries(raw string) []string {
	var out []string
	var b strings.Builder
	for i := 0; i < len(raw); {
		switch raw[i] {
		case '\r':
			out = append(out, b.String())
			b.WriteByte('\n')
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
		case '\n':
			out = append(out, b.String())
			b.WriteByte('\n')
			i++
		default:
			r, size := utf8.DecodeRuneInString(raw[i:])
			b.WriteRune(r)
			i += size
		}
	}
	return out
}

func (m *model) nativePasteBoundaries(now time.Time) ([]string, bool) {
	state := &m.nativePaste
	if m.clipboardText == nil {
		return nil, false
	}
	if state.hasClipInfo && now.Sub(state.clipAt) <= nativePasteCacheTTL {
		return state.boundaries, true
	}
	clip, err := m.clipboardText()
	if err != nil || clip == "" {
		return nil, false
	}
	boundaries := clipboardBoundaries(clip)
	state.boundaries = boundaries
	state.clipAt = now
	state.hasClipInfo = true
	return boundaries, true
}

// pastedEnter reports whether an Enter key press is actually a multiline
// paste newline injected by the legacy Windows console. Native conhost paste
// has no bracketed-paste markers and delivers line breaks as Enter key events;
// it queues the whole paste at once, so an Enter arriving immediately after
// text that matches the clipboard before a line break is treated as pasted
// text instead of a submit. Bracketed-paste terminals emit PasteMsg and never
// take this path.
func (m *model) pastedEnter(now time.Time) bool {
	if !m.nativePasteOn || m.clipboardText == nil {
		return false
	}
	last := m.nativePaste.lastTextAt
	if last.IsZero() {
		return false
	}
	gap := now.Sub(last)
	if gap < 0 || gap > nativePasteKeyGap {
		return false
	}
	value := m.input.Value()
	if value == "" {
		return false
	}
	boundaries, ok := m.nativePasteBoundaries(now)
	if !ok {
		return false
	}
	for _, prefix := range boundaries {
		if prefix != "" && strings.HasSuffix(value, prefix) {
			return true
		}
	}
	return false
}
