//go:build windows

package clipboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Read returns the PNG currently on the Windows clipboard.
func Read(ctx context.Context) (Image, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	f, err := os.CreateTemp("", "mote-clipboard-*.png")
	if err != nil {
		return Image{}, err
	}
	path := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(path) }()
	script := windowsClipboardScript(path)

	seen := map[string]bool{}
	for _, name := range []string{"powershell.exe", "pwsh.exe"} {
		bin, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		key := strings.ToLower(filepath.Clean(bin))
		if seen[key] {
			continue
		}
		seen[key] = true
		if _, err := runCommand(ctx, bin, windowsClipboardArgs(script)...); err != nil {
			if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 2 {
				return Image{}, fmt.Errorf("no PNG image found on Windows clipboard")
			}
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
		"if ([System.Windows.Forms.Clipboard]::ContainsData('PNG')) {\n" +
		"  $s = [System.Windows.Forms.Clipboard]::GetData('PNG')\n" +
		"  if ($s -is [System.IO.Stream]) {\n" +
		"    $fs = [System.IO.File]::Create('" + escaped + "')\n" +
		"    try { $s.CopyTo($fs) } finally { $fs.Dispose(); $s.Dispose() }\n" +
		"    exit 0\n" +
		"  }\n" +
		"}\n" +
		"$img = [System.Windows.Forms.Clipboard]::GetImage()\n" +
		"if ($null -ne $img) {\n" +
		"  $img.Save('" + escaped + "', [System.Drawing.Imaging.ImageFormat]::Png)\n" +
		"  exit 0\n" +
		"}\n" +
		"if ([System.Windows.Forms.Clipboard]::ContainsFileDropList()) {\n" +
		"  foreach ($f in [System.Windows.Forms.Clipboard]::GetFileDropList()) {\n" +
		"    if ($f -match '\\.(png|jpe?g|gif|bmp|webp)$' -and (Test-Path -LiteralPath $f)) {\n" +
		"      $b = [System.Drawing.Image]::FromFile($f)\n" +
		"      try { $b.Save('" + escaped + "', [System.Drawing.Imaging.ImageFormat]::Png) } finally { $b.Dispose() }\n" +
		"      exit 0\n" +
		"    }\n" +
		"  }\n" +
		"}\n" +
		"exit 2\n"
}
