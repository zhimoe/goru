package browser

import (
	"context"
	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/tools"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestBrowserBoundary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	ws := t.TempDir()
	bin := filepath.Join(ws, "fake")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nhead -c 400000 /dev/zero | tr '\\000' a"), 0700); err != nil {
		t.Fatal(err)
	}
	blocked := tools.NewRegistry()
	Register(blocked, config.WebToolsConfig{BrowserEnabled: true, BrowserBinary: bin}, ws, false, func(context.Context) string { return "s" }, nil)
	guarded, _ := blocked.Get("browser")
	for _, action := range []string{"eval", "click", "open"} {
		if _, err := guarded.Execute(t.Context(), map[string]any{"action": action, "value": "x", "ref": "body", "url": "https://example.org"}); err == nil {
			t.Error("missing egress policy", action)
		}
	}
	r := tools.NewRegistry()
	Register(r, config.WebToolsConfig{BrowserEnabled: true, BrowserBinary: bin}, ws, true, func(context.Context) string { return "s" }, nil)
	tool, _ := r.Get("browser")
	if _, err := tool.Execute(t.Context(), map[string]any{"action": "screenshot", "value": "../bad.png"}); err == nil {
		t.Error("outside screenshot")
	}
	if out, err := tool.Execute(t.Context(), map[string]any{"action": "snapshot"}); err != nil || len(out) > 300000 {
		t.Error("output limit", len(out), err)
	}
}
