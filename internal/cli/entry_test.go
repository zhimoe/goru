package cli

import (
	"github.com/zhimoe/aglet/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestInitCompetingAndEntryErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	results := make(chan int, 2)
	for range 2 {
		go func() { results <- Run([]string{"config", "init", "--path", path}) }()
	}
	a, b := <-results, <-results
	if !((a == 0 && b == 2) || (a == 2 && b == 0)) {
		t.Fatalf("exit codes %d %d", a, b)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != config.ExampleJSON {
		t.Fatal("incomplete config", err)
	}
	for _, args := range [][]string{{"run", "--yes", "--deny"}, {"config", "show", "--config", path + ".missing"}} {
		if Run(args) != 2 {
			t.Fatal(args)
		}
	}
}
