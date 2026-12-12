package llm

import (
	"fmt"
	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/protocol"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProviderContract(t *testing.T) {
	for _, model := range []string{"unknown", "claude-sonnet"} {
		if EstimateCost(model, protocol.Usage{CacheWriteTokens: 200}) <= 0 {
			t.Error("unpriced", model)
		}
	}
	local := config.ProviderProfile{RequiresAPIKey: new(false), Provider: config.ProviderOpenAI, BaseURL: "http://localhost:8080/v1"}
	if _, err := NewProvider(local, "", nil); err != nil {
		t.Error(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		body := string(data)
		if strings.Contains(r.URL.Path, "chat") {
			if !strings.Contains(body, "max_completion_tokens") || strings.Contains(body, "temperature") {
				t.Error("o-series", body)
			}
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
			fmt.Fprintln(w, "data: [DONE]")
		} else {
			if !strings.Contains(body, "cache_control") {
				t.Error("cache missing")
			}
			fmt.Fprintln(w, `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}
data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"idea"}}
data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed"}}
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"}}`)
		}
	}))
	defer srv.Close()
	for _, typ := range []config.ProviderType{config.ProviderOpenAI, config.ProviderAnthropic} {
		p, err := NewProvider(config.ProviderProfile{Provider: typ, BaseURL: srv.URL}, "key", srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		resp, err := p.Stream(t.Context(), Request{Model: "o4-mini", MaxTokens: 4096, Temperature: new(0.5), System: "test"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if typ == config.ProviderAnthropic && !strings.Contains(protocol.MarshalJSONString(resp), "signed") {
			t.Error("signature dropped")
		}
	}
}
