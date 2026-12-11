package diff

import "github.com/pmezard/go-difflib/difflib"

// Unified returns a unified diff between oldContent and newContent for the given path.
func Unified(path, oldContent, newContent string) string {
	if oldContent == newContent {
		return ""
	}
	u := difflib.UnifiedDiff{
		A:        difflib.SplitLines(oldContent),
		B:        difflib.SplitLines(newContent),
		FromFile: "a/" + path,
		ToFile:   "b/" + path,
		Context:  3,
	}
	text, err := difflib.GetUnifiedDiffString(u)
	if err != nil {
		return ""
	}
	return text
}
