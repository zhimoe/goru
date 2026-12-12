//go:build windows

package clipboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Read returns the PNG currently on the Windows clipboard.
func Read(ctx context.Context) (Image, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	f, err := os.CreateTemp("", "goru-clipboard-*.png")
	if err != nil {
		return Image{}, err
	}
	path := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(path) }()
	script := windowsClipboardScript(path)

	for _, name := range []string{"powershell.exe", "powershell", "pwsh.exe", "pwsh"} {
		bin, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if _, err := runCommand(ctx, bin, windowsClipboardArgs(script)...); err != nil {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return Image{}, err
		}
		return validate(data)
	}
	return Image{}, fmt.Errorf("no PNG image found on Windows clipboard")
}

func windowsClipboardArgs(script string) []string {
	return []string{"-NoProfile", "-STA", "-Command", script}
}

func windowsClipboardScript(path string) string {
	escaped := strings.ReplaceAll(path, "'", "''")
	return "Add-Type -AssemblyName System.Windows.Forms\n" +
		"Add-Type -AssemblyName System.Drawing\n" +
		"$img = [System.Windows.Forms.Clipboard]::GetImage()\n" +
		"if ($null -eq $img) { exit 2 }\n" +
		"$img.Save('" + escaped + "', [System.Drawing.Imaging.ImageFormat]::Png)\n"
}
