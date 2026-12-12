//go:build darwin

package clipboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Read returns the PNG currently on the macOS clipboard.
func Read(ctx context.Context) (Image, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if path, err := exec.LookPath("pngpaste"); err == nil {
		if out, err := runCommand(ctx, path, "-"); err == nil {
			return validate(out)
		}
	}

	path, err := appleScriptImage(ctx)
	if err != nil {
		return Image{}, err
	}
	defer func() { _ = os.Remove(path) }()
	data, err := os.ReadFile(path)
	if err != nil {
		return Image{}, err
	}
	return validate(data)
}

func appleScriptImage(ctx context.Context) (string, error) {
	f, err := os.CreateTemp("", "goru-clipboard-*.png")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	_ = os.Remove(path)
	script := fmt.Sprintf(`set pngData to the clipboard as «class PNGf»
set outFile to open for access POSIX file "%s" with write permission
set eof outFile to 0
write pngData to outFile
close access outFile`, appleScriptString(path))
	if _, err := runCommand(ctx, "osascript", "-e", script); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("no PNG image found on macOS clipboard: %w", err)
	}
	return path, nil
}

func appleScriptString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, `"`, `\"`)
}
