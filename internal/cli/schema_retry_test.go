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
	t.Setenv("MOTE_CONFIG_DIR", dir)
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

func TestHeadlessResumeApproval(t *testing.T) {
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	dir := t.TempDir()
	t.Setenv("MOTE_CONFIG_DIR", dir)
	t.Setenv("DEEPSEEK_API_KEY", "fixture-key")
	modes := make(chan string, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mode := "unknown"
		for _, v := range []string{"auto", "plan", "yolo"} {
			if bytes.Contains(b, []byte("Permission mode: "+v)) {
				mode = v
			}
		}
		modes <- mode
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\ndata: [DONE]\n")
	}))
	defer srv.Close()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"profiles":{"deepseek":{"base_url":"`+srv.URL+`"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ flag, want string }{{"yolo", "yolo"}, {"plan", "plan"}, {"", "yolo"}} {
		args := []string{"-p", "hello", "--session", "resume", "--workspace", dir, "--no-mcp"}
		if tc.flag != "" {
			args = append(args, "--approval", tc.flag)
		}
		var fail bytes.Buffer
		if rc := Run(args, strings.NewReader(""), io.Discard, &fail); rc != 0 {
			t.Fatal(rc, fail.String())
		}
		if got := <-modes; got != tc.want {
			t.Fatalf("approval %q: got %s, want %s", tc.flag, got, tc.want)
		}
	}
}
