package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/zhimoe/goru/internal/protocol"
)

type searchHit struct {
	role    string
	excerpt string
	id      string
}

func (m *model) cmdSearch(arg string) {
	query := strings.TrimSpace(arg)
	if query == "" {
		m.appendError("Usage: /search <query>")
		return
	}
	if m.busy {
		m.appendError("Finish or cancel the current turn before searching")
		return
	}
	msgs, err := m.rt.Store.ListBranch(m.ctx, m.sessionID, "")
	if err != nil {
		m.appendError(err.Error())
		return
	}
	terms := strings.Fields(strings.ToLower(query))
	var hits []searchHit
	for i := len(msgs) - 1; i >= 0 && len(hits) < 50; i-- {
		msg := msgs[i]
		text := searchableText(msg)
		if text == "" {
			continue
		}
		lower := strings.ToLower(text)
		ok := true
		for _, term := range terms {
			if !strings.Contains(lower, term) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		hits = append(hits, searchHit{role: string(msg.Role), excerpt: searchExcerpt(text, terms), id: msg.ID})
	}
	if len(hits) == 0 {
		m.appendNotice("No matches for " + query)
		return
	}
	items := make([]pickerItem, 0, len(hits))
	for _, hit := range hits {
		items = append(items, pickerItem{
			label: fmt.Sprintf("[%s] %s", hit.role, truncateCells(oneLine(hit.excerpt), 80)),
			desc:  shortID(hit.id),
			value: hit,
		})
	}
	m.openPicker(fmt.Sprintf("Search · %d match(es)", len(hits)), items, func(item pickerItem) tea.Cmd {
		hit, _ := item.value.(searchHit)
		m.revealSearchHit(hit)
		return nil
	})
}

func searchableText(msg protocol.Message) string {
	var b strings.Builder
	b.WriteString(msg.Content)
	b.WriteString("\n")
	b.WriteString(msg.Thinking)
	if msg.ToolRes != nil {
		b.WriteString("\n")
		b.WriteString(msg.ToolRes.Content)
	}
	for _, call := range msg.ToolCalls {
		b.WriteString("\n")
		b.WriteString(call.Name)
		b.WriteString(" ")
		b.WriteString(protocol.MarshalJSONString(call.Arguments))
	}
	return strings.TrimSpace(b.String())
}

func searchExcerpt(text string, terms []string) string {
	lower := strings.ToLower(text)
	idx := 0
	if len(terms) > 0 {
		if pos := strings.Index(lower, terms[0]); pos >= 0 {
			idx = max(0, pos-60)
		}
	}
	end := min(len(text), idx+220)
	return strings.TrimSpace(strings.ToValidUTF8(text[idx:end], ""))
}

func (m *model) revealSearchHit(hit searchHit) {
	if hit.excerpt == "" {
		m.appendNotice("Match " + shortID(hit.id))
		return
	}
	lines := []string{
		brandStyle.Render(fmt.Sprintf("Search result · %s · %s", hit.role, shortID(hit.id))),
		"",
	}
	lines = append(lines, strings.Split(boundOutput(sanitizeOutput(m.redact(hit.excerpt)), 4096), "\n")...)
	m.appendEntry(entry{kind: entryRaw, lines: lines, messageID: hit.id})
}
