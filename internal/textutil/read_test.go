package textutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefinitionLimit(t *testing.T) {
	p := filepath.Join(t.TempDir(), "def.md")
	for _, body := range []string{"abcd", "abcde", "---\nname: too long\n---"} {
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := ReadDefinition(p, 4)
		if len(body) == 4 && (err != nil || string(got) != body) || len(body) > 4 && err == nil {
			t.Fatalf("%q: %q %v", body, got, err)
		}
	}
}
