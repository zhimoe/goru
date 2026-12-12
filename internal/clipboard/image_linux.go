//go:build linux

package clipboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// Read returns the PNG currently on the Linux clipboard.
func Read(ctx context.Context) (Image, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if path, err := exec.LookPath("wl-paste"); err == nil {
			if out, err := runCommand(ctx, path, "--no-newline", "--type", "image/png"); err == nil {
				return validate(out)
			}
		}
	}
	if path, err := exec.LookPath("xclip"); err == nil {
		if out, err := runCommand(ctx, path, "-selection", "clipboard", "-t", "image/png", "-o"); err == nil {
			return validate(out)
		}
	}
	return Image{}, fmt.Errorf("no PNG image found; install wl-clipboard (Wayland) or xclip (X11)")
}
