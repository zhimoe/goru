package tui

import (
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/protocol"
)

func TestClipboardImageDraftAndClear(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	before := len(m.entries)
	if _, cmd := m.Update(clipboardImageMsg{img: protocol.ImageAttachment{
		MIMEType: "image/png",
		Data:     "iVBORw0KGgo=",
		Path:     "clipboard.png",
	}}); cmd == nil {
		t.Fatal("expected a toast tick command")
	}
	if len(m.entries) != before {
		t.Fatalf("image attachment entered the transcript: %+v", m.entries[before:])
	}
	if !strings.Contains(m.toast, "Attached image") {
		t.Fatalf("attachment toast = %q", m.toast)
	}
	if len(m.draftImages) != 1 {
		t.Fatalf("draft images = %d", len(m.draftImages))
	}
	lines := assertFrameWidth(t, m)
	plain := strings.Join(lines, "\n")
	if !strings.Contains(plain, "1 image attached") {
		t.Fatalf("image row missing: %s", plain)
	}
	m.cmdPaste("clear")
	if len(m.draftImages) != 0 {
		t.Fatal("draft images not cleared")
	}
}

func TestClipboardImageErrorIsToast(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	before := len(m.entries)
	m.Update(clipboardImageMsg{err: errClipboardTest{}})
	if len(m.entries) != before {
		t.Fatalf("image error entered the transcript: %+v", m.entries[before:])
	}
	if !strings.Contains(m.toast, "Image paste") {
		t.Fatalf("image error toast = %q", m.toast)
	}
}

type errClipboardTest struct{}

func (errClipboardTest) Error() string { return "no image" }
