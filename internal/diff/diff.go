package diff

import (
	"fmt"
	"strings"

	"github.com/pmezard/go-difflib/difflib"

	"github.com/zhimoe/aglet/internal/textutil"
)

const (
	maxLines = 2000
	maxBytes = 256 * 1024
)

// Unified returns a unified diff between oldText and newText, or "" when equal.
func Unified(path, oldText, newText string, contextLines int) string {
	if oldText == newText {
		return ""
	}
	if len(oldText) > maxBytes || len(newText) > maxBytes || strings.Count(oldText, "\n") > maxLines || strings.Count(newText, "\n") > maxLines {
		return fmt.Sprintf("Diff omitted for %s (preview limit exceeded; %d -> %d bytes)", path, len(oldText), len(newText))
	}
	oldText = strings.ReplaceAll(oldText, "\r\n", "\n")
	newText = strings.ReplaceAll(newText, "\r\n", "\n")
	if oldText == newText {
		return "Line endings changed (CRLF/LF)"
	}
	if strings.TrimSuffix(oldText, "\n") == strings.TrimSuffix(newText, "\n") {
		if strings.HasSuffix(newText, "\n") {
			return "Final newline added"
		}
		return "Final newline removed"
	}
	if contextLines < 0 {
		contextLines = 3
	}
	from := path
	var a []string
	if oldText == "" {
		from = "/dev/null"
	} else {
		a = splitLines(oldText)
	}
	d := difflib.UnifiedDiff{
		A:        a,
		B:        splitLines(newText),
		FromFile: from,
		ToFile:   path,
		Context:  contextLines,
	}
	var b strings.Builder
	if err := difflib.WriteUnifiedDiff(&b, d); err != nil {
		return ""
	}
	return truncate(b.String())
}

// splitLines keeps a trailing newline from producing a phantom empty line.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return difflib.SplitLines(strings.TrimSuffix(s, "\n"))
}

func truncate(s string) string {
	s = textutil.ClipBytes(s, maxBytes, "\n...[diff truncated]")
	lines := strings.Split(s, "\n")
	if len(lines) > maxLines {
		s = strings.Join(lines[:maxLines], "\n") + "\n...[diff truncated]"
	}
	return s
}
