package workspace

import (
	"slices"
	"testing"
)

func TestParseMentions(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"simple", "read @a.txt please", []string{"a.txt"}},
		{"start", "@a.txt", []string{"a.txt"}},
		{"subdir", "look at @src/main.go", []string{"src/main.go"}},
		{"quoted", `open @"docs/a b.md" now`, []string{"docs/a b.md"}},
		{"multiple", "@a.txt and @b/c.go", []string{"a.txt", "b/c.go"}},
		{"dedupe", "@a.txt @a.txt", []string{"a.txt"}},
		{"email", "mail a@b.com", nil},
		{"absolute", "@ /etc/passwd", nil},
		{"home", "@~/.ssh/id_rsa", nil},
		{"traversal", "@../secret", nil},
		{"drive", `@C:\secret.txt`, nil},
		{"unc", `@\\server\share`, nil},
		{"unterminated quote", `@"a b`, nil},
		{"punctuation kept", "see @README.md, then", []string{"README.md,"}},
		{"unicode space", "see\u00a0@a.txt", []string{"a.txt"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, m := range ParseMentions(tt.in) {
				got = append(got, m.Path)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("ParseMentions(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestMentionCandidates(t *testing.T) {
	got := MentionCandidates("README.md,")
	if !slices.Equal(got, []string{"README.md,", "README.md"}) {
		t.Fatalf("candidates = %v", got)
	}
}
