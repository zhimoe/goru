package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/zhimoe/mote/internal/protocol"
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
	if m.busy || m.asyncOp != "" {
		m.appendError("Finish or cancel the current operation before searching")
		return
	}
	msgs, err := m.rt.Store.SearchBranch(m.ctx, m.sessionID, "", query, 50)
	if err != nil {
		m.appendError(err.Error())
		return
	}
	terms := strings.Fields(strings.ToLower(query))
	hits := make([]searchHit, 0, len(msgs))
	for _, msg := range msgs {
		text := searchableText(msg)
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
	return msg.SearchText()
}

func searchExcerpt(text string, terms []string) string {
	runes := []rune(text)
	idx := 0
	if len(terms) > 0 {
		lower := strings.ToLower(text)
		if pos := strings.Index(lower, terms[0]); pos >= 0 {
			runePos := utf8.RuneCountInString(lower[:pos])
			if runePos < len(runes) {
				idx = max(0, runePos-60)
			}
		}
	}
	end := min(len(runes), idx+220)
	return strings.TrimSpace(string(runes[idx:end]))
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
