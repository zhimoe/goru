package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSchemaRetry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GORU_CONFIG_DIR", dir)
	t.Setenv("DEEPSEEK_API_KEY", "fixture-key")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !bytes.Contains(b, []byte("quantity")) {
			t.Error("schema absent")
		}
		text := "invalid"
		if calls.Add(1) > 1 {
			text = `{"quantity":2}`
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\ndata: [DONE]\n", text)
	}))
	defer srv.Close()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"profiles":{"deepseek":{"base_url":"`+srv.URL+`"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	var out, fail bytes.Buffer
	rc := Run([]string{"--no-session", "--no-mcp", "--workspace", dir, "-p", "test", "--output-schema", `{"type":"object","required":["quantity"]}`}, strings.NewReader(""), &out, &fail)
	if rc != 0 || calls.Load() != 2 || strings.TrimSpace(out.String()) != `{"quantity":2}` {
		t.Errorf("%d %d %s %s", rc, calls.Load(), out.String(), fail.String())
	}
}
