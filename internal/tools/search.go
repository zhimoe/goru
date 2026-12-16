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
// Matching all terms ranks ahead of partial matches so multi-tool queries
// (e.g. "web_fetch web_search") still find each requested tool.
// The caller holds the catalog read lock.
func (r *Registry) rankDeferred(ctx context.Context, rawTerms []string) []Tool {
	terms := make([]string, 0, len(rawTerms))
	for _, term := range rawTerms {
		if term != "" && !slices.Contains(terms, term) {
			terms = append(terms, term)
		}
	}
	if len(terms) == 0 {
		return nil
	}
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
	if avg == 0 {
		avg = 1
	}
	const k1, b = 1.2, 0.75
	scores := make(map[string]float64)
	hits := make(map[string]int)
	var matches []Tool
	for _, doc := range docs {
		norm := k1 * (1 - b + b*float64(doc.length)/avg)
		score := 0.0
		matched := 0
		for i, term := range terms {
			freq := float64(strings.Count(doc.text, term))
			if freq == 0 {
				continue
			}
			matched++
			idf := math.Log1p((float64(len(docs)-df[i]) + 0.5) / (float64(df[i]) + 0.5))
			score += idf * freq * (k1 + 1) / (freq + norm)
		}
		if matched == 0 {
			continue
		}
		scores[doc.tool.Name()] = score
		hits[doc.tool.Name()] = matched
		matches = append(matches, doc.tool)
	}
	slices.SortFunc(matches, func(a, b Tool) int {
		if c := cmp.Compare(hits[b.Name()], hits[a.Name()]); c != 0 {
			return c
		}
		if c := cmp.Compare(scores[b.Name()], scores[a.Name()]); c != 0 {
			return c
		}
		return cmp.Compare(a.Name(), b.Name())
	})
	return matches
}
