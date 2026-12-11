package httpapi

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/llm"
)

type echoProvider struct{}

func (echoProvider) Name() string { return "mock" }
func (echoProvider) Stream(_ context.Context, _ llm.Request, onDelta func(llm.Delta)) (llm.Response, error) {
	if onDelta != nil {
		onDelta(llm.Delta{Text: "hello from httpapi"})
	}
	return llm.Response{Text: "hello from httpapi", StopReason: "end_turn"}, nil
}

func TestHTTPAPISessionPromptWebUIAndAuth(t *testing.T) {
	rt, err := runtime.New(t.Context(), runtime.Options{
		Workspace:      t.TempDir(),
		InMemoryStore:  true,
		ApprovalMode:   "full-auto",
		DisableMCP:     true,
		CustomProvider: echoProvider{},
	})
	if err != nil {
		t.Fatalf("runtime.New: %v", err)
	}
	defer rt.Close()

	srv := NewServer(rt, "secret-token", true)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Embedded Web Terminal UI serves HTML at /.
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "GORU // WEB TERMINAL") {
		t.Fatalf("unexpected webui response: %d", resp.StatusCode)
	}

	// 2. Unauthorized API request rejected.
	resp, _ = http.Get(ts.URL + "/api/v1/doctor")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 3. Create session & run synchronous prompt with Bearer token.
	doJSON := func(method, path string, payload any) (*http.Response, []byte) {
		var r io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(t.Context(), method, ts.URL+path, r)
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("Content-Type", "application/json")
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res, out
	}

	res, out := doJSON(http.MethodPost, "/api/v1/sessions", map[string]any{"title": "biz-agent"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create session failed: %d %s", res.StatusCode, string(out))
	}
	var sess map[string]any
	_ = json.Unmarshal(out, &sess)
	sid := sess["id"].(string)

	res, out = doJSON(http.MethodPost, "/api/v1/sessions/"+sid+"/prompt", map[string]any{
		"prompt": "hello",
		"wait":   true,
	})
	if res.StatusCode != http.StatusOK || !strings.Contains(string(out), sid) {
		t.Fatalf("prompt failed: %d %s", res.StatusCode, string(out))
	}
}
