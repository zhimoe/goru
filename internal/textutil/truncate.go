// Package textutil provides UTF-8-aware text clipping for display and tool output.
package textutil

import (
	"strings"
	"unicode/utf8"
)

const Truncation = "\n...[truncated]"

// Bytes keeps at most max data bytes, followed by suffix when clipped.
// Invalid UTF-8 in input is replaced so the result can be displayed safely.
func Bytes(s string, limit int, suffix string) (string, bool) {
	limit = max(limit, 0)
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= limit {
		return s, false
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + suffix, true
}

// Runes keeps at most max Unicode code points, followed by suffix when clipped.
func Runes(s string, limit int, suffix string) (string, bool) {
	s = strings.ToValidUTF8(s, "�")
	count := 0
	for index := range s {
		if count >= limit {
			return s[:index] + suffix, true
		}
		count++
	}
	return s, false
}

func ClipBytes(s string, limit int, suffix string) string {
	out, _ := Bytes(s, limit, suffix)
	return out
}

func ClipRunes(s string, limit int, suffix string) string {
	out, _ := Runes(s, limit, suffix)
	return out
}
