package cli

import (
	"bytes"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/core/runtime"
	"github.com/zhimoe/mote/internal/transport/httpapi"
)

func TestResolveServeAuthTokenAndStartupLog(t *testing.T) {
	cases := []struct {
		name          string
		host          string
		flagTok       string
		envTok        string
		cfgTok        string
		wantGenerated bool
		wantToken     string
		wantAuth      bool
	}{
		{"loopback_empty", "127.0.0.1", "", "", "", false, "", false},
		{"loopback_whitespace", "localhost", "   ", "\t", " ", false, "", false},
		{"loopback_ipv6_empty", "::1", "", "", "", false, "", false},
		{"loopback_explicit_trimmed", "127.0.0.1", "  my-secret  ", "", "", false, "my-secret", true},
		{"non_loopback_empty_generates", "0.0.0.0", "", "", "", true, "", true},
		{"non_loopback_whitespace_generates", "0.0.0.0", "   ", "  ", "\n", true, "", true},
		{"non_loopback_lan_ip_generates", "192.168.1.10", "", "  ", "", true, "", true},
		{"non_loopback_explicit", "0.0.0.0", "", "env-secret ", "", false, "env-secret", true},
	}

	rt, err := runtime.New(t.Context(), runtime.Options{
		Workspace:     t.TempDir(),
		InMemoryStore: true,
		DisableMCP:    true,
	})
	if err != nil {
		t.Fatalf("runtime.New: %v", err)
	}
	defer rt.Close()

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tok, gen, err := resolveServeAuthToken(tc.host, tc.flagTok, tc.envTok, tc.cfgTok)
			if err != nil {
				t.Fatalf("resolveServeAuthToken: %v", err)
			}
			if gen != tc.wantGenerated {
				t.Fatalf("generated = %v, want %v", gen, tc.wantGenerated)
			}
			if tc.wantToken != "" && tok != tc.wantToken {
				t.Fatalf("token = %q, want %q", tok, tc.wantToken)
			}
			if tc.wantAuth && strings.TrimSpace(tok) == "" {
				t.Fatalf("expected non-empty token for %s", tc.name)
			}
			if !tc.wantAuth && tok != "" {
				t.Fatalf("expected empty token for %s, got %q", tc.name, tok)
			}

			// Verify startup log NEVER prints the bearer token.
			var out bytes.Buffer
			logServeStartup(&out, "http://"+tc.host+":4096", tok != "", gen)
			if tok != "" && strings.Contains(out.String(), tok) {
				t.Fatalf("startup stdout leaked bearer token: %q", out.String())
			}

			// Verify non-loopback anonymous requests always get 401.
			if !isLoopbackHost(tc.host) {
				srv := httpapi.NewServer(rt, tok, false)
				req := httptest.NewRequest(http.MethodGet, "/api/v1/doctor", nil)
				rec := httptest.NewRecorder()
				srv.Handler().ServeHTTP(rec, req)
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("non-loopback anonymous request status = %d, want 401", rec.Code)
				}
			}
		})
	}
}

func TestHeadlessFlagOrderAndSchema(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOTE_CONFIG_DIR", dir)
	t.Setenv("DEEPSEEK_API_KEY", "fixture-key")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"{\"n\":7}"},"finish_reason":"stop"}]}
data: [DONE]
`))
	}))
	defer srv.Close()
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"profiles":{"deepseek":{"base_url":"`+srv.URL+`"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	schema := filepath.Join(dir, "schema.json")
	if err := os.WriteFile(schema, []byte(`{"type":"object","required":["n"],"properties":{"n":{"type":"integer"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"text", "json", "stream-json"} {
		var out, fail bytes.Buffer
		path := filepath.Join(dir, "out-"+format)
		args := []string{"--no-session", "--no-mcp", "--workspace", dir, "-p", "test", "--output-format", format, "--output-file", path, "--output-schema", schema}
		if rc := Run(args, strings.NewReader(""), &out, &fail); rc != 0 {
			t.Fatalf("%s: %d %s", format, rc, fail.String())
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != `{"n":7}` {
			t.Fatalf("%s: %q %v", format, b, err)
		}
		args[len(args)-1] = `{"type":"object","required":["missing"]}`
		if rc := Run(args, strings.NewReader(""), &out, &fail); rc == 0 || !strings.Contains(fail.String(), "missing") {
			t.Fatalf("schema violation: %d %s", rc, fail.String())
		}
	}
}

func TestParseCommonWithPositionalsAndMCPUsage(t *testing.T) {
	fs := flag.NewFlagSet("mcp login", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cf := bindCommonFlags(fs)
	pos, err := parseCommonWithPositionals(fs, []string{"--workspace", "/tmp/ws", "office", "--config=/tmp/config.json"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pos) != 1 || pos[0] != "office" || cf.workspace != "/tmp/ws" || cf.configPath != "/tmp/config.json" {
		t.Fatalf("pos=%v workspace=%q config=%q", pos, cf.workspace, cf.configPath)
	}
	pos, err = parseCommonWithPositionals(fs, []string{"--", "--server"})
	if err != nil || len(pos) != 1 || pos[0] != "--server" {
		t.Fatalf("terminator positional = %v err=%v", pos, err)
	}

	var out, errBuf bytes.Buffer
	if code := Run([]string{"mcp", "--help"}, strings.NewReader(""), &out, &errBuf); code != 0 || !strings.Contains(out.String(), "mcp login") {
		t.Fatalf("help code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"mcp", "login"}, strings.NewReader(""), &out, &errBuf); code != 2 || !strings.Contains(errBuf.String(), "usage: mote mcp login") {
		t.Fatalf("missing server code=%d err=%q", code, errBuf.String())
	}
}

func TestMCPLoginLogoutCLIErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MOTE_CONFIG_DIR", home)
	t.Setenv("MOTE_DATA_DIR", home)
	cfg := `{"mcp_servers":{"remote":{"enabled":true,"transport":"http","url":"http://127.0.0.1:1/mcp","oauth":{"enabled":true}}}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	var out, errBuf bytes.Buffer
	if code := Run([]string{"mcp", "login", "missing", "--workspace", ws}, strings.NewReader(""), &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "unknown MCP server") {
		t.Fatalf("unknown server code=%d err=%q", code, errBuf.String())
	}
	if code := Run([]string{"mcp", "logout", "remote", "--workspace", ws}, strings.NewReader(""), &out, &errBuf); code != 0 {
		t.Fatalf("logout without credential code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	cfgOff := `{"mcp_servers":{"plain":{"enabled":true,"transport":"http","url":"http://127.0.0.1:1/mcp"}}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(cfgOff), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"mcp", "login", "plain", "--workspace", ws}, strings.NewReader(""), &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "does not enable oauth") {
		t.Fatalf("oauth disabled code=%d err=%q", code, errBuf.String())
	}
}
