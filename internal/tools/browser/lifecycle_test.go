package browser

import (
	"context"
	"errors"
	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/sandbox"
	"github.com/zhimoe/goru/internal/tools"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestChrome(t *testing.T) {
	bin := os.Getenv("GORU_TEST_BROWSER")
	if bin == "" {
		t.Skip("set GORU_TEST_BROWSER to an isolated agent-browser binary")
	}
	home, err := os.MkdirTemp("/tmp", "goru-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	dir := home
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", home)
	sb := sandbox.New(dir, config.SandboxConfig{Mode: "workspace-write", Require: true})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/page", 302)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<p>goru-fixture</p>"))
	}))
	defer srv.Close()
	reg := tools.NewRegistry()
	mgr := Register(reg, config.WebToolsConfig{BrowserEnabled: true, BrowserBinary: bin}, dir, true, func(context.Context) string { return "test" }, sb)
	tool, _ := reg.Get("browser")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	call := func(action string) string {
		out, err := tool.Execute(ctx, map[string]any{"action": action, "url": srv.URL, "value": "test.png"})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return out
	}
	defer func() {
		if err := mgr.CloseSession(""); err != nil {
			t.Error(err)
		}
	}()
	call("open")
	if !strings.Contains(call("get_text"), "goru-fixture") {
		t.Error("redirect lost")
	}
	call("screenshot")
	if b, err := os.ReadFile(filepath.Join(dir, "test.png")); err != nil || !strings.HasPrefix(string(b), "\x89PNG") {
		t.Fatal("invalid screenshot", err)
	}
}

func TestProcessErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX helper")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "helper")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncase $3 in close) echo closed >> log;; snapshot) exec sleep 10;; *) exit 3;; esac\n"), 0700); err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	mgr := Register(reg, config.WebToolsConfig{BrowserEnabled: true, BrowserBinary: bin}, dir, true, func(context.Context) string { return "test" }, nil)
	tool, _ := reg.Get("browser")
	if _, err := tool.Execute(t.Context(), map[string]any{"action": "back"}); err == nil {
		t.Fatal("lost exit error")
	}
	for _, want := range []error{context.Canceled, context.DeadlineExceeded} {
		ctx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
		if want == context.Canceled {
			cancel()
		}
		_, err := tool.Execute(ctx, map[string]any{"action": "snapshot"})
		cancel()
		if !errors.Is(err, want) {
			t.Errorf("expected %v, got %v", want, err)
		}
	}
	if err := mgr.CloseSession("test"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "log")); err != nil || string(b) != "closed\n" {
		t.Fatal("close missing", err)
	}
}
