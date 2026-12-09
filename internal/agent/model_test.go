package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/permissions"
)

func TestModelSwitchKeepsSessionAndRetries(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Temperature *float32          `json:"temperature"`
			Model       string            `json:"model"`
			Messages    []json.RawMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body.Temperature == nil || *body.Temperature != 0 {
			t.Errorf("request temperature = %v", body.Temperature)
		}
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Retry-After-Ms", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.Header().Set("Retry-After-Ms", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			if body.Model == "second" && len(body.Messages) < 3 {
				t.Errorf("history missing from second turn: %d messages", len(body.Messages))
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"id\":\"reply\",\"object\":\"chat.completion.chunk\",\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", body.Model, body.Model)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("AGLET_TEST_MODEL_KEY", "test-key")
	cfg := config.Defaults()
	cfg.Agent.Temperature = new(float32(0))
	cfg.Workspace = t.TempDir()
	cfg.SessionDB = filepath.Join(cfg.Workspace, "sessions.db")
	cfg.Profiles[cfg.DefaultProfile] = config.Profile{
		Model: "first", API: "chat_completions", BaseURL: server.URL,
		APIKeyEnv: "AGLET_TEST_MODEL_KEY", ContextWindow: 16000,
	}
	rt, err := New(t.Context(), cfg, Options{Policy: permissions.NewPolicy(cfg.Permissions)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	id := rt.SessionID()
	image := genai.NewPartFromBytes([]byte{137, 80, 78, 71, 13, 10, 26, 10}, "image/png")
	image.InlineData.DisplayName = "sample.png"
	run := func(prompt string, images ...*genai.Part) string {
		t.Helper()
		var text strings.Builder
		if err := rt.RunWithImages(t.Context(), prompt, images, func(ev Event) {
			if ev.Type == EventTextDelta {
				text.WriteString(ev.Text)
			}
		}); err != nil {
			t.Fatal(err)
		}
		return text.String()
	}
	if got := run("initial prompt", image); got != "first" {
		t.Fatalf("first response = %q", got)
	}
	if err := rt.SetModel("second"); err != nil {
		t.Fatal(err)
	}
	if got := run("follow-up"); got != "second" {
		t.Fatalf("second response = %q", got)
	}
	if rt.SessionID() != id || requests.Load() != 4 {
		t.Fatalf("session %q; requests %d", rt.SessionID(), requests.Load())
	}
	history, err := rt.History(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range history {
		if ev.Author == "user" && ev.Text == "[image: sample.png]" {
			return
		}
	}
	t.Fatal("image missing from replay")
}

func TestNativeProviders(t *testing.T) {
	cases := []struct {
		provider, path, payload string
	}{
		{"anthropic", "/v1/messages", `{"id":"msg_test","type":"message","role":"assistant","model":"native-test","content":[{"type":"text","text":"native"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`},
		{"gemini", "/v1beta/models/native-test:generateContent", `{"candidates":[{"content":{"role":"model","parts":[{"text":"native"}]},"finishReason":"STOP"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					t.Errorf("request path = %q, want %q", r.URL.Path, tc.path)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tc.payload)
			}))
			t.Cleanup(server.Close)
			t.Setenv("AGLET_TEST_NATIVE_KEY", "test-key")
			llm, err := buildModel(config.Profile{
				Provider: tc.provider, Model: "native-test", APIKeyEnv: "AGLET_TEST_NATIVE_KEY", BaseURL: server.URL,
			})
			if err != nil {
				t.Fatal(err)
			}
			var text string
			for res, err := range llm.GenerateContent(t.Context(), &model.LLMRequest{
				Contents: []*genai.Content{genai.NewContentFromText("ping", genai.RoleUser)},
			}, false) {
				if err != nil {
					t.Fatal(err)
				}
				if res.Content != nil {
					text += contentText(res.Content)
				}
			}
			if text != "native" {
				t.Fatalf("native response = %q", text)
			}
		})
	}
}
