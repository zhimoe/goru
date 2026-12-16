package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhimoe/mote/internal/config"
	"github.com/zhimoe/mote/internal/tools"
)

func TestWebFetchEgressAllowAndDeny(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://localhost:"+strings.Split(r.Host, ":")[1]+"/final", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>fixture-body</body></html>"))
	}))
	defer srv.Close()
	host := strings.Split(strings.TrimPrefix(srv.URL, "http://"), ":")[0]

	call := func(cfg config.WebToolsConfig) (string, error) {
		reg := tools.NewRegistry()
		Register(reg, cfg, true)
		tool, _ := reg.Get("web_fetch")
		return tool.Execute(context.Background(), map[string]any{"url": srv.URL + "/page"})
	}
	if out, err := call(config.WebToolsConfig{FetchEnabled: true, AllowedDomains: []string{host}}); err != nil || !strings.Contains(out, "fixture-body") {
		t.Fatalf("allowlisted fetch: %q %v", out, err)
	}
	if _, err := call(config.WebToolsConfig{FetchEnabled: true, AllowedDomains: []string{"example.com"}}); err == nil || !strings.Contains(err.Error(), "allowlist") {
		t.Fatalf("non-allowlisted fetch error = %v", err)
	}
	if _, err := call(config.WebToolsConfig{FetchEnabled: true, DeniedDomains: []string{host}}); err == nil || !strings.Contains(err.Error(), "deny") {
		t.Fatalf("denied fetch error = %v", err)
	}
	if _, err := call(config.WebToolsConfig{FetchEnabled: true, AllowedDomains: []string{"example.com"}, DeniedDomains: []string{"example.com"}}); err == nil {
		t.Fatal("deny should win over allow")
	}

	// Redirects are rechecked against the deny rule.
	reg := tools.NewRegistry()
	Register(reg, config.WebToolsConfig{FetchEnabled: true, DeniedDomains: []string{"localhost"}}, true)
	tool, _ := reg.Get("web_fetch")
	if _, err := tool.Execute(context.Background(), map[string]any{"url": srv.URL + "/redirect"}); err == nil {
		t.Fatal("redirect to denied host was not blocked")
	}
}
