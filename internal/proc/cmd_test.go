package proc

import (
	"strings"
	"testing"
)

func TestCommandUsesPlatformShell(t *testing.T) {
	cmd := Command(t.Context(), "echo aglet")
	Configure(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "aglet" {
		t.Fatalf("shell output = %q, %v", out, err)
	}
}
