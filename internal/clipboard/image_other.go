//go:build !darwin && !linux && !windows

package clipboard

import (
	"context"
	"errors"
)

// Read is unsupported on this platform.
func Read(context.Context) (Image, error) {
	return Image{}, errors.New("clipboard image paste is not supported on this platform")
}
