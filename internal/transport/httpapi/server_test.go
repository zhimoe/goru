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
	"github.com/zhimoe/goru/internal/protocol"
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

	snippet := func(b []byte) string {
		const maxLen = 256
		if len(b) > maxLen {
			return string(b[:maxLen]) + "...(truncated)"
		}
		return string(b)
	}

	// 1. Embedded Web Terminal UI serves HTML at /.
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("GET / read body: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "GORU // WEB TERMINAL") {
		t.Fatalf("GET / unexpected response: status=%d body=%q", resp.StatusCode, snippet(body))
	}

	// 2. Unauthorized API request rejected.
	resp, err = http.Get(ts.URL + "/api/v1/doctor")
	if err != nil {
		t.Fatalf("GET /api/v1/doctor: %v", err)
	}
	unauthBody, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("GET /api/v1/doctor read body: %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/doctor expected 401 without token, got status=%d body=%q", resp.StatusCode, snippet(unauthBody))
	}

	// 3. Create session & run synchronous prompt with Bearer token.
	doJSON := func(method, path string, payload any) (*http.Response, []byte) {
		var r io.Reader
		if payload != nil {
			b, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("%s %s marshal payload: %v", method, path, err)
			}
			r = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, ts.URL+path, r)
		if err != nil {
			t.Fatalf("%s %s new request: %v", method, path, err)
		}
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("Content-Type", "application/json")
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer res.Body.Close()
		out, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatalf("%s %s read body: %v", method, path, err)
		}
		return res, out
	}

	res, out := doJSON(http.MethodPost, "/api/v1/sessions", map[string]any{"title": "biz-agent"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/sessions failed: status=%d body=%q", res.StatusCode, snippet(out))
	}
	var sess map[string]any
	if err := json.Unmarshal(out, &sess); err != nil {
		t.Fatalf("POST /api/v1/sessions decode JSON: %v (body=%q)", err, snippet(out))
	}
	sid, ok := sess["id"].(string)
	if !ok || strings.TrimSpace(sid) == "" {
		t.Fatalf("POST /api/v1/sessions missing string id in response: %q", snippet(out))
	}

	promptPath := "/api/v1/sessions/" + sid + "/prompt"
	res, out = doJSON(http.MethodPost, promptPath, map[string]any{
		"prompt": "hello",
		"wait":   true,
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("POST %s failed: status=%d body=%q", promptPath, res.StatusCode, snippet(out))
	}
	var promptResp struct {
		SessionID string             `json:"session_id"`
		Trace     protocol.TurnTrace `json:"trace"`
	}
	if err := json.Unmarshal(out, &promptResp); err != nil {
		t.Fatalf("POST %s decode response: %v (body=%q)", promptPath, err, snippet(out))
	}
	if promptResp.SessionID != sid || promptResp.Trace.SessionID != sid {
		t.Fatalf("POST %s session_id mismatch: top=%q trace=%q want=%q", promptPath, promptResp.SessionID, promptResp.Trace.SessionID, sid)
	}
	if promptResp.Trace.StopReason != "end_turn" {
		t.Fatalf("POST %s trace.StopReason = %q, want %q (error=%q)", promptPath, promptResp.Trace.StopReason, "end_turn", promptResp.Trace.Error)
	}
	if promptResp.Trace.Error != "" {
		t.Fatalf("POST %s unexpected trace.Error = %q", promptPath, promptResp.Trace.Error)
	}
	if promptResp.Trace.Steps != 1 {
		t.Fatalf("POST %s trace.Steps = %d, want 1", promptPath, promptResp.Trace.Steps)
	}

	// 4. Invalid permission mode rejected with 400 and preserves previous mode.
	res, out = doJSON(http.MethodPost, "/api/v1/mode", map[string]any{"mode": "bogus-mode"})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST /api/v1/mode invalid expected 400, got %d body=%q", res.StatusCode, snippet(out))
	}
	if rt.Policy.Mode() != "full-auto" {
		t.Fatalf("policy mode changed on invalid SetMode: got %q, want full-auto", rt.Policy.Mode())
	}
}
