// Package clipboard reads PNG images from the operating-system clipboard.
package clipboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// MaxImageBytes bounds clipboard image input.
const MaxImageBytes = 10 << 20

var pngMagic = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// Image is a validated PNG from the clipboard.
type Image struct {
	Data     []byte
	MIMEType string
	Name     string
}

var runCommand = defaultRunCommand

func defaultRunCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("%s: %w: %s", name, err, msg)
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return out, nil
}

func validate(data []byte) (Image, error) {
	if len(data) < len(pngMagic) {
		return Image{}, errors.New("clipboard does not contain a PNG image")
	}
	if !bytes.HasPrefix(data, pngMagic) {
		return Image{}, errors.New("clipboard image is not PNG")
	}
	if len(data) > MaxImageBytes {
		return Image{}, fmt.Errorf("clipboard image exceeds %d bytes", MaxImageBytes)
	}
	return Image{Data: data, MIMEType: "image/png", Name: "clipboard.png"}, nil
}
