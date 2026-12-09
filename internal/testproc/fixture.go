// Package testproc supplies portable subprocess fixtures for integration tests.
package testproc

import (
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func Command(t *testing.T, action, value string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(exe)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	return filepath.Base(exe) + " -test.run=TestFixtureProcess -- " + action + " " + base64.RawURLEncoding.EncodeToString([]byte(value))
}
func Run() {
	for i, arg := range os.Args {
		if arg != "--" || i+1 >= len(os.Args) {
			continue
		}
		action := os.Args[i+1]
		var data []byte
		if i+2 < len(os.Args) {
			var err error
			data, err = base64.RawURLEncoding.DecodeString(os.Args[i+2])
			if err != nil {
				os.Exit(1)
			}
		}
		switch action {
		case "echo":
			fmt.Print(string(data))
		case "block":
			io.Copy(io.Discard, os.Stdin)
			fmt.Fprint(os.Stderr, string(data))
			os.Exit(2)
		case "mark":
			if err := os.WriteFile(string(data), nil, 0600); err != nil {
				os.Exit(1)
			}
		case "wait":
			time.Sleep(time.Minute)
		case "chunks":
			fmt.Print("a")
			time.Sleep(20 * time.Millisecond)
			fmt.Print("b")
		case "large":
			fmt.Print(strings.Repeat("x", 200000))
		default:
			os.Exit(1)
		}
		os.Exit(0)
	}
}
