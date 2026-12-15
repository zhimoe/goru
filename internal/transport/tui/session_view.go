package tui

import (
	"fmt"
	"strings"

	"github.com/zhimoe/mote/internal/protocol"
)

// applySession replaces the visible transcript with a persisted session branch.
func (m *model) applySession(sess protocol.Session, msgs []protocol.Message) {
	m.sessionTools[m.sessionID] = m.disabledTools
	m.initDraft = nil
	m.sessionID = sess.ID
	m.entries = nil
	m.selection = nil
	m.toolEntries = map[string]int{}
	m.usage = protocol.Usage{}
	m.contextTokens = 0
	m.streamBuf.Reset()
	m.thinkBuf.Reset()
	m.phase = ""
	m.phaseDetail = ""
	m.restorePlanMode()
	m.draftImages = nil
	m.clipboardReading = false
	m.disabledTools = m.sessionTools[sess.ID]
	if m.disabledTools == nil {
		m.disabledTools = map[string]bool{}
	}
	m.autoClosed = false
	m.menuCacheKey = ""
	m.input.SetValue("")
	m.input.Placeholder = "Ask anything · /login · /help · !shell · Ctrl+J newline"

	for _, msg := range msgs {
		switch msg.Role {
		case protocol.RoleUser:
			if msg.Kind == "steer" {
				m.entries = append(m.entries, entry{kind: entryNotice, text: "Steer: " + oneLine(msg.Content), messageID: msg.ID})
				continue
			}
			m.entries = append(m.entries, entry{kind: entryUser, text: msg.Content, messageID: msg.ID})
			if len(msg.Images) > 0 {
				m.entries = append(m.entries, entry{kind: entryNotice, text: fmt.Sprintf("[%d image(s) attached]", len(msg.Images)), messageID: msg.ID})
			}
		case protocol.RoleAssistant:
			if msg.Kind == "compaction" {
				m.entries = append(m.entries, entry{kind: entryNotice, text: "Compaction: " + oneLine(msg.Content), messageID: msg.ID})
			}
			if strings.TrimSpace(msg.Thinking) != "" {
				m.entries = append(m.entries, entry{kind: entryThinking, text: msg.Thinking, messageID: msg.ID})
			}
			if strings.TrimSpace(msg.Content) != "" {
				m.entries = append(m.entries, entry{kind: entryAssistant, text: msg.Content, messageID: msg.ID})
			}
			for _, call := range msg.ToolCalls {
				m.entries = append(m.entries, entry{
					kind:      entryTool,
					title:     call.Name,
					detail:    summarizeToolArgs(call.Arguments),
					messageID: msg.ID,
				})
				if call.ID != "" {
					m.toolEntries[call.ID] = len(m.entries) - 1
				}
			}
		case protocol.RoleTool:
			res := msg.ToolRes
			if res == nil {
				continue
			}
			if idx, ok := m.toolEntries[res.ToolCallID]; ok {
				e := &m.entries[idx]
				e.text = sanitizeOutput(res.Content)
				e.isError = res.IsError
				e.meta = formatDurationMS(int(res.DurationMS))
				if e.detail == "" {
					e.detail = summarizeToolResult(res.Content)
				}
				delete(m.toolEntries, res.ToolCallID)
			} else {
				m.entries = append(m.entries, entry{
					kind:      entryTool,
					title:     cmpOr(res.Name, "tool"),
					text:      sanitizeOutput(res.Content),
					isError:   res.IsError,
					meta:      formatDurationMS(int(res.DurationMS)),
					messageID: msg.ID,
				})
			}
		}
	}
	if u, _, err := m.rt.SessionUsage(m.ctx, sess.ID); err == nil {
		m.usage = u
	}
	m.trimEntries()
	m.refreshBanner()
	m.refreshViewport(true)
}

func cmpOr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
