package tools

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
)

// rankDeferred uses BM25 over visible tools. Keep substring matching so
// partial names, underscore-separated identifiers and CJK queries still work.
// The caller holds the catalog read lock.
func (r *Registry) rankDeferred(ctx context.Context, terms []string) []Tool {
	type document struct {
		tool   Tool
		text   string
		length int
	}
	var docs []document
	var total int
	df := make([]int, len(terms))
	for name, t := range r.deferred {
		if !Allowed(ctx, name) {
			continue
		}
		text := strings.ToLower(name + " " + t.Description())
		length := len(strings.Fields(text))
		total += length
		docs = append(docs, document{t, text, length})
		for i, term := range terms {
			if strings.Contains(text, term) {
				df[i]++
			}
		}
	}
	if len(docs) == 0 {
		return nil
	}
	avg := float64(total) / float64(len(docs))
	const k1, b = 1.2, 0.75
	scores := make(map[string]float64)
	var matches []Tool
nextDoc:
	for _, doc := range docs {
		norm := k1 * (1 - b + b*float64(doc.length)/avg)
		score := 0.0
		for i, term := range terms {
			freq := float64(strings.Count(doc.text, term))
			if freq == 0 {
				continue nextDoc
			}
			idf := math.Log1p((float64(len(docs)-df[i]) + 0.5) / (float64(df[i]) + 0.5))
			score += idf * freq * (k1 + 1) / (freq + norm)
		}
		scores[doc.tool.Name()] = score
		matches = append(matches, doc.tool)
	}
	slices.SortFunc(matches, func(a, b Tool) int {
		if c := cmp.Compare(scores[b.Name()], scores[a.Name()]); c != 0 {
			return c
		}
		return cmp.Compare(a.Name(), b.Name())
	})
	return matches
}
