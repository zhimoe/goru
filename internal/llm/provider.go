package llm

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/protocol"
)

// Delta represents a single streaming increment from an LLM provider.
type Delta struct {
	Text     string
	Thinking string
}

// Request is the normalized provider-agnostic LLM request.
type Request struct {
	Model        string
	System       string
	Messages     []protocol.Message
	Tools        []protocol.ToolSpec
	MaxTokens    int
	Temperature  *float64
	ExtraHeaders map[string]string
}

// Response is the final assembled response from a streaming LLM call.
type Response struct {
	Text       string
	Thinking   string
	ToolCalls  []protocol.ToolCall
	Usage      protocol.Usage
	StopReason string
}

// Provider is the unified interface implemented by DeepSeek, OpenAI, and Anthropic adapters.
type Provider interface {
	Name() string
	Stream(ctx context.Context, req Request, onDelta func(Delta)) (Response, error)
}

// NewProvider builds a retry-wrapped streaming Provider for the given profile.
func NewProvider(profile config.ProviderProfile, apiKey string, httpClient *http.Client) (Provider, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("missing API key for provider %q (run `goru login` or set %s)", profile.Provider, profile.APIKeyEnv)
	}
	client := httpClient
	if client == nil {
		client = &http.Client{Timeout: 0} // streaming governed by context deadline
	}
	var base Provider
	switch profile.Provider {
	case config.ProviderAnthropic:
		baseURL := cmp.Or(strings.TrimRight(profile.BaseURL, "/"), "https://api.anthropic.com")
		base = &AnthropicProvider{
			BaseURL: baseURL,
			APIKey:  apiKey,
			Headers: profile.Headers,
			Client:  client,
		}
	case config.ProviderDeepSeek:
		baseURL := cmp.Or(strings.TrimRight(profile.BaseURL, "/"), "https://api.deepseek.com/v1")
		base = &OpenAIProvider{
			ProviderName: "deepseek",
			BaseURL:      baseURL,
			APIKey:       apiKey,
			Headers:      profile.Headers,
			Client:       client,
		}
	case config.ProviderOpenAI, "":
		baseURL := cmp.Or(strings.TrimRight(profile.BaseURL, "/"), "https://api.openai.com/v1")
		base = &OpenAIProvider{
			ProviderName: "openai",
			BaseURL:      baseURL,
			APIKey:       apiKey,
			Headers:      profile.Headers,
			Client:       client,
		}
	default:
		// OpenAI-compatible fallback
		baseURL := strings.TrimRight(profile.BaseURL, "/")
		if baseURL == "" {
			return nil, fmt.Errorf("custom provider %q requires base_url", profile.Provider)
		}
		base = &OpenAIProvider{
			ProviderName: string(profile.Provider),
			BaseURL:      baseURL,
			APIKey:       apiKey,
			Headers:      profile.Headers,
			Client:       client,
		}
	}
	return &RetryProvider{
		Inner:       base,
		MaxAttempts: 5,
		BaseDelay:   time.Second,
		MaxDelay:    30 * time.Second,
	}, nil
}

// EstimateCost returns an approximate USD cost for common DeepSeek, OpenAI, and Anthropic models.
func EstimateCost(model string, u protocol.Usage) float64 {
	m := strings.ToLower(model)
	var inPerM, outPerM, cachePerM float64
	switch {
	case strings.Contains(m, "deepseek-reasoner"):
		inPerM, outPerM, cachePerM = 0.55, 2.19, 0.14
	case strings.Contains(m, "deepseek"):
		inPerM, outPerM, cachePerM = 0.27, 1.10, 0.07
	case strings.Contains(m, "claude-opus"):
		inPerM, outPerM, cachePerM = 15.0, 75.0, 1.50
	case strings.Contains(m, "claude-sonnet"):
		inPerM, outPerM, cachePerM = 3.0, 15.0, 0.30
	case strings.Contains(m, "claude-3-5-haiku"), strings.Contains(m, "claude-haiku"):
		inPerM, outPerM, cachePerM = 0.80, 4.0, 0.08
	case strings.Contains(m, "gpt-4.1-nano"):
		inPerM, outPerM, cachePerM = 0.10, 0.40, 0.025
	case strings.Contains(m, "gpt-4.1-mini"), strings.Contains(m, "gpt-4o-mini"):
		inPerM, outPerM, cachePerM = 0.40, 1.60, 0.10
	case strings.Contains(m, "gpt-4.1"), strings.Contains(m, "gpt-4o"):
		inPerM, outPerM, cachePerM = 2.0, 8.0, 0.50
	case strings.Contains(m, "o4-mini"), strings.Contains(m, "o3-mini"):
		inPerM, outPerM, cachePerM = 1.10, 4.40, 0.275
	default:
		return 0
	}
	nonCached := max(0, u.InputTokens-u.CacheReadTokens)
	return (float64(nonCached)*inPerM + float64(u.CacheReadTokens)*cachePerM + float64(u.OutputTokens)*outPerM) / 1_000_000.0
}
