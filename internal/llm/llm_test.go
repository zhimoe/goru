package llm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/protocol"
)

func TestOpenAIStreamAndRetry(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("retry-after-ms", "10")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"reasoning_content":"think..."}}]}`)
		_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Hello "}}]}`)
		_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"world","tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`)
		_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.txt\"}"}}]},"finish_reason":"tool_calls"}]}`)
		_, _ = fmt.Fprintln(w, `data: {"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20}}`)
		_, _ = fmt.Fprintln(w, `data: [DONE]`)
	}))
	defer srv.Close()

	p, err := NewProvider(config.ProviderProfile{
		Provider: config.ProviderDeepSeek,
		BaseURL:  srv.URL,
		Model:    "deepseek-reasoner",
	}, "test-key", srv.Client())
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	rp := p.(*RetryProvider)
	rp.BaseDelay = 5 * time.Millisecond

	var gotText, gotThink string
	resp, err := p.Stream(t.Context(), Request{
		Model:    "deepseek-reasoner",
		Messages: []protocol.Message{{Role: protocol.RoleUser, Content: "hi"}},
	}, func(d Delta) {
		gotText += d.Text
		gotThink += d.Thinking
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts.Load())
	}
	if gotText != "Hello world" || gotThink != "think..." {
		t.Fatalf("unexpected deltas: text=%q think=%q", gotText, gotThink)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "read_file" || resp.ToolCalls[0].Arguments["path"] != "a.txt" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if resp.Usage.InputTokens != 100 || resp.Usage.OutputTokens != 20 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
}

func TestAnthropicStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "ant-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintln(w, `data: {"type":"message_start","message":{"usage":{"input_tokens":50,"output_tokens":0}}}`)
		_, _ = fmt.Fprintln(w, `data: {"type":"content_block_start","index":0,"content_block":{"type":"text"}}`)
		_, _ = fmt.Fprintln(w, `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi!"}}`)
		_, _ = fmt.Fprintln(w, `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu_1","name":"list_dir"}}`)
		_, _ = fmt.Fprintln(w, `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\".\"}"}}`)
		_, _ = fmt.Fprintln(w, `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":15}}`)
	}))
	defer srv.Close()

	p, err := NewProvider(config.ProviderProfile{
		Provider: config.ProviderAnthropic,
		BaseURL:  srv.URL,
		Model:    "claude-sonnet-4-20250514",
	}, "ant-key", srv.Client())
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	resp, err := p.Stream(t.Context(), Request{
		Model:    "claude-sonnet-4-20250514",
		Messages: []protocol.Message{{Role: protocol.RoleUser, Content: "hi"}},
	}, nil)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if resp.Text != "Hi!" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "list_dir" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.Usage.InputTokens != 50 || resp.Usage.OutputTokens != 15 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
}

func TestIncompleteProviderStreams(t *testing.T) {
	for _, tc := range []struct {
		provider config.ProviderType
		data     string
	}{
		{config.ProviderOpenAI, `{"choices":[{"delta":{"content":"unfinished"}}]}`},
		{config.ProviderAnthropic, `{"type":"message_start"}`},
		{config.ProviderOpenAI, `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"write_file","arguments":"{"}}]},"finish_reason":"tool_calls"}]}`},
		{config.ProviderAnthropic, `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"write_file"}}
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{"}}
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}`},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprintln(w, "data:", tc.data) }))
		t.Cleanup(srv.Close)
		p, err := NewProvider(config.ProviderProfile{Provider: tc.provider, BaseURL: srv.URL}, "fixture", srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		res, err := p.Stream(t.Context(), Request{Model: "test"}, nil)
		if err == nil || len(res.ToolCalls) != 0 {
			t.Fatalf("provider %s accepted partial stream: %+v", tc.provider, res)
		}
	}
}
