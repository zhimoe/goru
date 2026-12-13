package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadHeadlessImages(t *testing.T) {
	ws := t.TempDir()
	png := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("payload")...)
	if err := os.WriteFile(filepath.Join(ws, "a.png"), png, 0600); err != nil {
		t.Fatal(err)
	}
	imgs, err := loadHeadlessImages(ws, []string{"a.png"})
	if err != nil {
		t.Fatal(err)
	}
	if len(imgs) != 1 || imgs[0].MIMEType != "image/png" || imgs[0].Path != "a.png" || imgs[0].Data == "" {
		t.Fatalf("images = %+v", imgs)
	}
	if _, err := loadHeadlessImages(ws, []string{"../a.png"}); err == nil {
		t.Fatal("traversal accepted")
	}
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadHeadlessImages(ws, []string{"a.txt"}); err == nil || !strings.Contains(err.Error(), "unsupported type") {
		t.Fatalf("unsupported image = %v", err)
	}
}
