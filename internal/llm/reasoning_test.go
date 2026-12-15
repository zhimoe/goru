package llm

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/zhimoe/mote/internal/config"
)

func reasoningServer(t *testing.T, bodies *[]string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		*bodies = append(*bodies, string(data))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
		fmt.Fprintln(w, "data: [DONE]")
	}))
}

func callProvider(t *testing.T, kind config.ProviderType, model, level string, bodies *[]string) {
	t.Helper()
	srv := reasoningServer(t, bodies)
	defer srv.Close()
	p, err := NewProvider(config.ProviderProfile{
		Provider:        kind,
		BaseURL:         srv.URL,
		Model:           model,
		ReasoningEffort: level,
	}, "key", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Stream(t.Context(), Request{
		Model:           model,
		MaxTokens:       1024,
		ReasoningEffort: level,
	}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestDeepSeekThinkingPayload(t *testing.T) {
	var bodies []string
	callProvider(t, config.ProviderDeepSeek, "deepseek-flash", "high", &bodies)
	if len(bodies) != 1 {
		t.Fatalf("requests = %d", len(bodies))
	}
	body := bodies[0]
	if !strings.Contains(body, `"thinking":{"type":"enabled"}`) || !strings.Contains(body, `"reasoning_effort":"high"`) {
		t.Fatalf("enabled payload = %s", body)
	}

	bodies = nil
	callProvider(t, config.ProviderDeepSeek, "deepseek-flash", "off", &bodies)
	if body := bodies[0]; !strings.Contains(body, `"thinking":{"type":"disabled"}`) || strings.Contains(body, `"reasoning_effort"`) {
		t.Fatalf("disabled payload = %s", body)
	}

	bodies = nil
	callProvider(t, config.ProviderDeepSeek, "deepseek-chat", "high", &bodies)
	if body := bodies[0]; strings.Contains(body, `"thinking"`) || strings.Contains(body, `"reasoning_effort"`) {
		t.Fatalf("legacy payload = %s", body)
	}
}

func TestOpenAIReasoningPayload(t *testing.T) {
	var bodies []string
	callProvider(t, config.ProviderOpenAI, "o4-mini", "low", &bodies)
	body := bodies[0]
	if !strings.Contains(body, `"reasoning_effort":"low"`) || !strings.Contains(body, "max_completion_tokens") || strings.Contains(body, `"temperature"`) {
		t.Fatalf("o4 payload = %s", body)
	}

	bodies = nil
	callProvider(t, config.ProviderOpenAI, "gpt-4.1", "high", &bodies)
	if body := bodies[0]; strings.Contains(body, `"reasoning_effort"`) {
		t.Fatalf("gpt-4.1 payload = %s", body)
	}
}
