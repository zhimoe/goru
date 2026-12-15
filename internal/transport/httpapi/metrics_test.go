package httpapi

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhimoe/goru/internal/llm"
	"github.com/zhimoe/goru/internal/protocol"
)

type meteredProvider struct{ echoProvider }

func (meteredProvider) Stream(_ context.Context, _ llm.Request, _ func(llm.Delta)) (llm.Response, error) {
	return llm.Response{Text: "done", StopReason: "end_turn", Usage: protocol.Usage{InputTokens: 9, OutputTokens: 3}}, nil
}
func TestServerTelemetry(t *testing.T) {
	rt := queueRuntime(t, true, meteredProvider{})
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	s := NewServerWithLogger(rt, "private-token", false, logger)
	defer s.Shutdown(context.Background())
	h := s.Handler()
	request := func(method, path, body, token, id string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Request-ID", id)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w
	}
	request("GET", "/metrics", "", "", "", 401)
	w := request("POST", "/api/v1/sessions/s/prompt", `{"prompt":"private-message","wait":true}`, "private-token", "req-123", 200)
	if w.Header().Get("X-Request-ID") != "req-123" {
		t.Fatal(w.Header())
	}
	s.observeTools([]protocol.ToolTrace{{ToolName: "read_file", Status: "ok"}})
	w = request("GET", "/metrics", "", "private-token", "private-token", 200)
	if got := w.Header().Get("X-Request-ID"); got == "" || got == "private-token" {
		t.Fatal(got)
	}
	for _, want := range []string{"goru_active_turns 0", "goru_queue_depth 0", "goru_llm_request_duration_seconds_count{", `type="input"} 9`, `type="output"} 3`, `goru_tool_calls_total{tool="read_file",status="ok"} 1`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("missing %s: %s", want, w.Body)
		}
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 2 {
		t.Fatal(logs.String())
	}
	for _, line := range lines {
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil || fields["request_id"] != "req-123" || fields["session_id"] != "s" || fields["turn_id"] == nil {
			t.Fatal(line, err)
		}
	}
	if strings.Contains(logs.String()+w.Body.String(), "private-") {
		t.Fatal("request data exposed")
	}
}
