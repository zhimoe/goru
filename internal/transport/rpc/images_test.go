package rpc

import (
	"encoding/base64"
	"testing"
)

func TestRPCImages(t *testing.T) {
	data := base64.StdEncoding.EncodeToString([]byte("png"))
	imgs, err := rpcImages([]any{map[string]any{"mime_type": "image/png", "data": data, "path": "a.png"}})
	if err != nil || len(imgs) != 1 || imgs[0].Path != "a.png" {
		t.Fatalf("images = %+v, %v", imgs, err)
	}
	if _, err := rpcImages([]any{map[string]any{"mime_type": "text/plain", "data": data}}); err == nil {
		t.Fatal("non-image accepted")
	}
	if _, err := rpcImages([]any{map[string]any{"mime_type": "image/png", "data": "not-base64"}}); err == nil {
		t.Fatal("invalid base64 accepted")
	}
	many := make([]any, 5)
	for i := range many {
		many[i] = map[string]any{"mime_type": "image/png", "data": data}
	}
	if _, err := rpcImages(many); err == nil {
		t.Fatal("too many images accepted")
	}
}
