package workspace

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Mention is one workspace-relative @path reference in a prompt.
type Mention struct {
	Raw  string
	Path string
}

// ParseMentions extracts well-formed, workspace-relative @path mentions.
// Quoted paths (@"docs/a b.md") and unquoted paths are supported. Absolute
// paths, home paths, Windows drive/UNC paths, traversal, and control characters
// are rejected. Duplicate paths are collapsed.
func ParseMentions(text string) []Mention {
	var out []Mention
	seen := map[string]bool{}
	for i := 0; i < len(text); {
		if text[i] != '@' || !mentionBoundary(text, i) {
			i++
			continue
		}
		start := i
		i++
		var rawPath string
		if i < len(text) && text[i] == '"' {
			i++
			var b strings.Builder
			closed := false
			for i < len(text) {
				c := text[i]
				if c == '\\' && i+1 < len(text) && (text[i+1] == '"' || text[i+1] == '\\') {
					b.WriteByte(text[i+1])
					i += 2
					continue
				}
				if c == '"' {
					i++
					closed = true
					break
				}
				b.WriteByte(c)
				i++
			}
			if !closed {
				continue
			}
			rawPath = b.String()
		} else {
			startPath := i
			for i < len(text) {
				r, size := utf8.DecodeRuneInString(text[i:])
				if unicode.IsSpace(r) {
					break
				}
				i += size
			}
			rawPath = text[startPath:i]
		}
		if path, ok := cleanMentionPath(rawPath); ok {
			if !seen[path] {
				seen[path] = true
				out = append(out, Mention{Raw: text[start:i], Path: path})
			}
		}
	}
	return out
}

func mentionBoundary(text string, i int) bool {
	if i == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(text[:i])
	return unicode.IsSpace(r)
}

func cleanMentionPath(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\x00\r\n") {
		return "", false
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "\\") || strings.HasPrefix(raw, "~") || strings.Contains(raw, ":") {
		return "", false
	}
	slashed := strings.ReplaceAll(raw, "\\", "/")
	slashed = strings.TrimPrefix(slashed, "./")
	for _, part := range strings.Split(slashed, "/") {
		if part == ".." {
			return "", false
		}
	}
	slashed = strings.TrimSuffix(slashed, "/")
	if slashed == "" || slashed == "." {
		return "", false
	}
	return filepath.ToSlash(filepath.Clean(slashed)), true
}

// MentionCandidates returns the exact path followed by a punctuation-trimmed
// variant, which lets prompts like "see @README.md, then..." resolve without
// treating punctuation as part of the filename when the exact file is absent.
func MentionCandidates(path string) []string {
	out := []string{path}
	trimmed := strings.TrimRight(path, ",.;:!?)]}")
	if trimmed != "" && trimmed != path {
		out = append(out, trimmed)
	}
	return out
}
