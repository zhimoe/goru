package tui

import (
	"strings"
	"testing"

	"github.com/zhimoe/goru/internal/protocol"
)

func TestClipboardImageDraftAndClear(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	if _, cmd := m.Update(clipboardImageMsg{img: protocol.ImageAttachment{
		MIMEType: "image/png",
		Data:     "iVBORw0KGgo=",
		Path:     "clipboard.png",
	}}); cmd != nil {
		t.Fatal("unexpected command")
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

func TestClipboardImageErrorIsNotice(t *testing.T) {
	m, _ := newTestModel(t, "fixture-key")
	m.Update(clipboardImageMsg{err: errClipboardTest{}})
	if len(m.entries) == 0 || !strings.Contains(m.entries[len(m.entries)-1].text, "Image paste") {
		t.Fatalf("error notice missing: %+v", m.entries)
	}
}

type errClipboardTest struct{}

func (errClipboardTest) Error() string { return "no image" }
