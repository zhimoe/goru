package clipboard

import (
	"bytes"
	"testing"
)

func TestValidatePNG(t *testing.T) {
	valid := append(append([]byte{}, pngMagic...), 1, 2, 3)
	img, err := validate(valid)
	if err != nil || img.MIMEType != "image/png" || !bytes.Equal(img.Data, valid) {
		t.Fatalf("validate = %+v, %v", img, err)
	}
	if _, err := validate([]byte("text")); err == nil {
		t.Fatal("short data accepted")
	}
	if _, err := validate([]byte("not a png image")); err == nil {
		t.Fatal("non-PNG accepted")
	}
	huge := append(append([]byte{}, pngMagic...), make([]byte, MaxImageBytes)...)
	if _, err := validate(huge); err == nil {
		t.Fatal("oversized image accepted")
	}
}
