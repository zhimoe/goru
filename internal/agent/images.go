package agent

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"google.golang.org/genai"
)

const (
	MaxImagesPerTurn = 4
	maxImageBytes    = 5 * 1024 * 1024
)

// LoadImage reads an image the user selected as model input.
func LoadImage(path string) (*genai.Part, error) {
	stat, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > maxImageBytes {
		return nil, fmt.Errorf("%q must be a regular image of at most %d bytes", path, maxImageBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(stat, opened) {
		return nil, fmt.Errorf("%q changed while being opened", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxImageBytes {
		return nil, fmt.Errorf("%q is larger than %d bytes", path, maxImageBytes)
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
	default:
		return nil, fmt.Errorf("%q is not a PNG, JPEG, WebP, or GIF image", path)
	}
	p := genai.NewPartFromBytes(data, mime)
	p.InlineData.DisplayName = filepath.Base(path)
	return p, nil
}
