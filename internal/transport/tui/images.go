package tui

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/zhimoe/goru/internal/clipboard"
	"github.com/zhimoe/goru/internal/protocol"
)

func (m *model) pasteImage() tea.Cmd {
	if m.clipboardReading {
		return nil
	}
	m.clipboardReading = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 8*time.Second)
		defer cancel()
		img, err := clipboard.Read(ctx)
		if err != nil {
			return clipboardImageMsg{err: err}
		}
		return clipboardImageMsg{img: protocol.ImageAttachment{
			MIMEType: img.MIMEType,
			Data:     base64.StdEncoding.EncodeToString(img.Data),
			Path:     img.Name,
		}}
	}
}

func (m *model) cmdPaste(arg string) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "clear", "off":
		m.draftImages = nil
		m.layout()
		m.refreshViewport(false)
		m.nextCmd = m.showToast("Cleared attached images", false)
	default:
		m.nextCmd = m.pasteImage()
	}
}

func (m *model) imageLine(width int) string {
	n := len(m.draftImages)
	if n == 0 {
		return ""
	}
	label := fmt.Sprintf("%d image(s) attached", n)
	if n == 1 {
		label = "1 image attached"
		if name := strings.TrimSpace(m.draftImages[0].Path); name != "" {
			label += " · " + name
		}
	}
	label += " · /paste clear"
	return fitLine("  "+brandStyle.Render("[img] ")+mutedStyle.Render(truncateCells(label, max(10, width-9))), width)
}
