package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/zhimoe/mote/internal/protocol"
)

type askUIState struct {
	req        protocol.AskRequest
	reply      chan protocol.AskResponse
	questions  []protocol.AskQuestion
	structured bool

	qIdx      int
	optIdx    int
	selected  map[int]bool
	otherMode bool
	answers   []protocol.AskAnswer
}

func newAskUIState(msg askPromptMsg) *askUIState {
	st := &askUIState{
		req:      msg.req,
		reply:    msg.reply,
		selected: map[int]bool{},
	}
	if len(msg.req.Questions) > 0 {
		st.questions = msg.req.Questions
		st.structured = true
	} else {
		opts := make([]protocol.AskOption, 0, len(msg.req.Options))
		for _, label := range msg.req.Options {
			opts = append(opts, protocol.AskOption{Label: label})
		}
		allowOther := msg.req.AllowOther || len(opts) == 0
		st.questions = []protocol.AskQuestion{{
			ID:         "q1",
			Question:   msg.req.Question,
			Options:    opts,
			Multiple:   msg.req.Multiple,
			AllowOther: allowOther,
		}}
	}
	if len(st.questions) > 0 && len(st.questions[0].Options) == 0 {
		st.otherMode = true
	}
	return st
}

func (a *askUIState) current() protocol.AskQuestion {
	if a == nil || a.qIdx < 0 || a.qIdx >= len(a.questions) {
		return protocol.AskQuestion{}
	}
	return a.questions[a.qIdx]
}

func (a *askUIState) totalOptions() int {
	q := a.current()
	n := len(q.Options)
	if n > 0 && q.AllowOther {
		n++
	}
	return n
}

func (a *askUIState) isOtherOption(idx int) bool {
	q := a.current()
	return len(q.Options) > 0 && q.AllowOther && idx == len(q.Options)
}

func (a *askUIState) hasStructuredOptions() bool {
	return len(a.current().Options) > 0
}

func (m *model) handleAskKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	a := m.askUI
	if a == nil {
		return m, nil
	}
	key := msg.String()
	q := a.current()

	if key == "ctrl+c" {
		m.cancelAsk("Cancelled active turn")
		if m.busy {
			m.rt.CancelTurn(m.ctx, m.sessionID, "")
		}
		return m, nil
	}
	if key == "esc" {
		if a.otherMode && len(q.Options) > 0 {
			a.otherMode = false
			m.input.SetValue("")
			m.layout()
			return m, nil
		}
		m.cancelAsk("Cancelled question")
		return m, nil
	}

	// Option navigation when structured choices are shown and not typing custom text.
	if a.hasStructuredOptions() && !a.otherMode {
		total := a.totalOptions()
		switch key {
		case "up", "k":
			if total > 0 {
				a.optIdx = (a.optIdx - 1 + total) % total
			}
			return m, nil
		case "down", "j", "tab":
			if total > 0 {
				a.optIdx = (a.optIdx + 1) % total
			}
			return m, nil
		case "space", " ":
			if q.Multiple && !a.isOtherOption(a.optIdx) {
				a.selected[a.optIdx] = !a.selected[a.optIdx]
				return m, nil
			}
		case "enter":
			if a.isOtherOption(a.optIdx) {
				a.otherMode = true
				m.input.SetValue("")
				m.input.Placeholder = "Type custom answer · Enter submit · Esc back"
				m.layout()
				return m, nil
			}
			var chosen []string
			if q.Multiple {
				for i, opt := range q.Options {
					if a.selected[i] {
						chosen = append(chosen, opt.Label)
					}
				}
				if len(chosen) == 0 && a.optIdx >= 0 && a.optIdx < len(q.Options) {
					chosen = []string{q.Options[a.optIdx].Label}
				}
			} else if a.optIdx >= 0 && a.optIdx < len(q.Options) {
				chosen = []string{q.Options[a.optIdx].Label}
			}
			m.recordAskAnswer(protocol.AskAnswer{ID: q.ID, Selected: chosen})
			return m, nil
		}
		// Allow number keys 1-9 for quick selection.
		if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
			idx := int(key[0] - '1')
			if idx < total {
				a.optIdx = idx
				if a.isOtherOption(idx) {
					a.otherMode = true
					m.input.SetValue("")
					m.input.Placeholder = "Type custom answer · Enter submit · Esc back"
					m.layout()
				} else if q.Multiple {
					a.selected[idx] = !a.selected[idx]
				} else {
					m.recordAskAnswer(protocol.AskAnswer{ID: q.ID, Selected: []string{q.Options[idx].Label}})
				}
			}
		}
		return m, nil
	}

	// Free-text or "Other" input mode.
	if key == "enter" {
		text := strings.TrimSpace(m.input.Value())
		if text == "" {
			return m, nil
		}
		m.input.SetValue("")
		m.recordAskAnswer(protocol.AskAnswer{ID: q.ID, CustomText: text})
		return m, nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.layout()
	return m, cmd
}

func (m *model) recordAskAnswer(ans protocol.AskAnswer) {
	a := m.askUI
	if a == nil {
		return
	}
	a.answers = append(a.answers, ans)
	a.qIdx++
	a.optIdx = 0
	clear(a.selected)
	a.otherMode = false
	if a.qIdx < len(a.questions) {
		if len(a.questions[a.qIdx].Options) == 0 {
			a.otherMode = true
			m.input.Placeholder = "Answer: " + a.questions[a.qIdx].Question
		}
		m.layout()
		return
	}

	var resp protocol.AskResponse
	var summaryParts []string
	if a.structured {
		resp.Answers = a.answers
		for _, item := range a.answers {
			if len(item.Selected) > 0 {
				summaryParts = append(summaryParts, strings.Join(item.Selected, ", "))
			} else if item.CustomText != "" {
				summaryParts = append(summaryParts, item.CustomText)
			}
		}
	} else {
		first := a.answers[0]
		if len(first.Selected) > 0 {
			resp.Answer = strings.Join(first.Selected, ", ")
		} else {
			resp.Answer = first.CustomText
		}
		summaryParts = append(summaryParts, resp.Answer)
	}
	a.reply <- resp
	m.pendingAsk = nil
	m.askUI = nil
	m.input.Placeholder = defaultInputPlaceholder
	m.nextPrompt()
	m.layout()
	m.appendNotice("Answered: " + strings.Join(summaryParts, " · "))
}

func (m *model) cancelAsk(notice string) {
	if m.askUI != nil {
		m.askUI.reply <- protocol.AskResponse{Cancelled: true}
	} else if m.pendingAsk != nil {
		m.pendingAsk.reply <- protocol.AskResponse{Cancelled: true}
	}
	m.pendingAsk = nil
	m.askUI = nil
	m.input.SetValue("")
	m.input.Placeholder = defaultInputPlaceholder
	m.nextPrompt()
	m.layout()
	m.appendNotice(notice)
}

func (m *model) askModal(width int) []string {
	a := m.askUI
	if a == nil {
		return nil
	}
	q := a.current()
	panelWidth := min(max(40, width-4), 86)
	if panelWidth+2 > width-1 {
		panelWidth = max(10, width-3)
	}
	inner := max(10, panelWidth-8)

	var lines []string
	title := "Question"
	if len(a.questions) > 1 {
		title = fmt.Sprintf("Question %d/%d", a.qIdx+1, len(a.questions))
	}
	if q.Header != "" {
		title += " · " + q.Header
	}
	lines = append(lines, brandStyle.Render(truncateCells(title, inner)), "")
	for _, wl := range wrapCells(sanitizeOutput(q.Question), inner) {
		lines = append(lines, textStyle.Render(wl))
	}
	lines = append(lines, "")

	if a.hasStructuredOptions() {
		for i, opt := range q.Options {
			marker := "  "
			if i == a.optIdx && !a.otherMode {
				marker = "▸ "
			}
			check := ""
			if q.Multiple {
				if a.selected[i] {
					check = "[x] "
				} else {
					check = "[ ] "
				}
			}
			row := fmt.Sprintf("%s%s%d. %s", marker, check, i+1, opt.Label)
			if i == a.optIdx && !a.otherMode {
				lines = append(lines, selectedRowStyle.Render(padCells(truncateCells(row, inner), inner)))
			} else {
				lines = append(lines, textStyle.Render(truncateCells(row, inner)))
			}
			if opt.Description != "" {
				for _, dl := range wrapCells(opt.Description, max(8, inner-6)) {
					lines = append(lines, "      "+mutedStyle.Render(dl))
				}
			}
		}
		if q.AllowOther {
			idx := len(q.Options)
			marker := "  "
			if idx == a.optIdx || a.otherMode {
				marker = "▸ "
			}
			row := fmt.Sprintf("%s%d. Other (type custom answer below)", marker, idx+1)
			if idx == a.optIdx && !a.otherMode {
				lines = append(lines, selectedRowStyle.Render(padCells(truncateCells(row, inner), inner)))
			} else {
				lines = append(lines, mutedStyle.Render(truncateCells(row, inner)))
			}
		}
		lines = append(lines, "")
	}

	hint := "Type your answer below · Enter submit · Esc cancel"
	if a.hasStructuredOptions() && !a.otherMode {
		if q.Multiple {
			hint = "↑/↓ move · Space toggle · Enter confirm · Esc cancel"
		} else {
			hint = "↑/↓ move · 1-9 / Enter select · Esc cancel"
		}
	} else if a.otherMode && a.hasStructuredOptions() {
		hint = "Type custom answer below · Enter submit · Esc back to choices"
	}
	for _, hl := range wrapCells(hint, inner) {
		lines = append(lines, dimStyle.Render(hl))
	}

	panel := panelStyle.Width(panelWidth).Render(strings.Join(lines, "\n"))
	placed := lipgloss.Place(width, m.bodyHeight(), lipgloss.Center, lipgloss.Center, panel)
	return strings.Split(placed, "\n")
}
