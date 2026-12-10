package proc

import (
	"strings"
	"testing"
)

func TestCommandUsesPlatformShell(t *testing.T) {
	cmd := Command(t.Context(), "echo goru")
	Configure(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "goru" {
		t.Fatalf("shell output = %q, %v", out, err)
	}
}
