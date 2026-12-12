//go:build windows

package clipboard

import (
	"strings"
	"testing"
)

func TestWindowsClipboardScript(t *testing.T) {
	script := windowsClipboardScript(`C:\tmp\a'b.png`)
	for _, want := range []string{"System.Windows.Forms", "GetImage", "ImageFormat]::Png", `C:\tmp\a''b.png`} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q: %s", want, script)
		}
	}
	args := windowsClipboardArgs(script)
	if len(args) < 2 || args[1] != "-STA" {
		t.Fatalf("args = %v, want -STA", args)
	}
}
