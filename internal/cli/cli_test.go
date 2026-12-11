package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/transport/httpapi"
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
