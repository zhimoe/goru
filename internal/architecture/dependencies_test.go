package architecture

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const internalPrefix = "github.com/zhimoe/aglet/internal/"

func forbiddenDependency(from, to string) bool {
	from, _, _ = strings.Cut(from, "/")
	to, _, _ = strings.Cut(to, "/")
	switch from {
	case "cli", "headless", "tui":
		return false
	case "config", "plan", "proc", "textutil":
		if to == "agent" {
			return true
		}
	}
	return slices.Contains([]string{"cli", "headless", "tui"}, to)
}

func TestInternalDependencies(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "list", "-mod=vendor", "-json", "./internal/...")
	cmd.Dir = "../.."
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			t.Fatalf("go list: %v\n%s", err, exit.Stderr)
		}
		t.Fatal(err)
	}
	// go list emits a stream of JSON objects rather than an array.
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg struct {
			ImportPath string
			Deps       []string
		}
		if err := decoder.Decode(&pkg); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		from := strings.TrimPrefix(pkg.ImportPath, internalPrefix)
		for _, dep := range pkg.Deps {
			to, internal := strings.CutPrefix(dep, internalPrefix)
			if internal && forbiddenDependency(from, to) {
				t.Errorf("%s depends on %s", pkg.ImportPath, dep)
			}
		}
	}
}

func TestDependencyRules(t *testing.T) {
	for _, tt := range []struct {
		from, to  string
		forbidden bool
	}{
		{"tools", "tui", true},
		{"tools/search", "tui/widgets", true},
		{"session", "headless", true},
		{"mcp", "cli", true},
		{"config", "agent", true},
		{"agent", "tools", false},
		{"tui", "agent", false},
	} {
		if got := forbiddenDependency(tt.from, tt.to); got != tt.forbidden {
			t.Errorf("forbiddenDependency(%q, %q) = %v, want %v", tt.from, tt.to, got, tt.forbidden)
		}
	}
}
