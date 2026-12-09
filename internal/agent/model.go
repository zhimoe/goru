package agent

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/openai/openai-go/v3/option"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/model/openaimodel"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/genai"

	"github.com/zhimoe/aglet/internal/config"
	mcpmanager "github.com/zhimoe/aglet/internal/mcp"
)

func buildModel(profile config.Profile) (model.LLM, error) {
	apiKey := os.Getenv(profile.APIKeyEnv)
	if apiKey == "" {
		return nil, fmt.Errorf("environment variable %s is empty (required for model %s)", profile.APIKeyEnv, profile.Model)
	}
	switch profile.Provider {
	case "anthropic":
		return anthropicmodel.NewModel(context.Background(), profile.Model, anthropicmodel.ClientConfig{
			APIKey: apiKey, BaseURL: profile.BaseURL, MaxRetries: new(2),
		})
	case "gemini":
		return gemini.NewModel(context.Background(), profile.Model, &genai.ClientConfig{
			Backend: genai.BackendGeminiAPI, APIKey: apiKey,
			HTTPOptions: genai.HTTPOptions{
				BaseURL:      profile.BaseURL,
				RetryOptions: &genai.HTTPRetryOptions{Attempts: new(int32(3))},
			},
		})
	}
	api := openaimodel.APIChatCompletions
	if profile.API == "responses" {
		api = openaimodel.APIResponses
	}
	return openaimodel.NewModel(context.Background(), profile.Model, &openaimodel.ClientConfig{
		APIKey:  apiKey,
		BaseURL: profile.BaseURL,
		API:     api,
		// The SDK handles transient HTTP failures and honors Retry-After.
		// Retrying at the runner level could replay tool side effects.
		Options: []option.RequestOption{option.WithMaxRetries(2)},
	})
}

func (r *Runtime) buildRunner(llm model.LLM) (*runner.Runner, error) {
	a, err := llmagent.New(llmagent.Config{
		Name:        rootAgentName,
		Description: "A terminal coding agent with filesystem, shell, MCP, web and subagent tools.",
		Model:       llm,
		InstructionProvider: func(adkagent.ReadonlyContext) (string, error) {
			return r.systemPrompt, nil
		},
		Tools:                 r.rootTools,
		GenerateContentConfig: r.genConfig,
	})
	if err != nil {
		return nil, fmt.Errorf("create agent: %w", err)
	}
	return runner.New(runner.Config{
		AppName:        r.appName,
		Agent:          a,
		SessionService: r.store.Service,
		Compaction:     r.compaction,
		PluginConfig:   runner.PluginConfig{Plugins: pluginList(r.hookPlugin)},
	})
}

// ContextWindow reports the configured capacity for the profile's declared model.
func (r *Runtime) ContextWindow() int {
	profile := r.cfg.Profiles[r.profile]
	if profile.Model != r.ModelName() {
		return 0
	}
	return profile.ContextWindow
}

// SetModel changes the model for subsequent turns in the current profile.
func (r *Runtime) SetModel(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("model name is required")
	}
	if !r.runMu.TryLock() {
		return fmt.Errorf("wait for the current turn to finish before changing models")
	}
	defer r.runMu.Unlock()
	if name == r.ModelName() {
		return nil
	}
	_, profile, err := r.cfg.ResolveProfile(r.profile, name)
	if err != nil {
		return err
	}
	llm := r.testLLM
	if llm == nil {
		llm, err = buildModel(profile)
		if err != nil {
			return err
		}
	}
	next, err := r.buildRunner(llm)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runner, r.llm, r.modelName = next, llm, name
	return nil
}

func (r *Runtime) connectMCP(ctx context.Context, servers map[string]config.MCPServerConfig, strict bool) (*mcpmanager.Manager, error) {
	names := make([]string, 0, len(r.localTools))
	for _, t := range r.localTools {
		names = append(names, t.Name())
	}
	return mcpmanager.New(ctx, servers, r.toolDeps.Policy, r.toolDeps.Approver, strict, r.log, names...)
}

// ReloadMCP replaces the MCP connections and tools while keeping the current
// model, session, and local tools. A failed load leaves the current runner usable.
func (r *Runtime) ReloadMCP(ctx context.Context, servers map[string]config.MCPServerConfig) error {
	if !r.runMu.TryLock() {
		return fmt.Errorf("wait for the current turn to finish before reloading MCP")
	}
	defer r.runMu.Unlock()
	manager, err := r.connectMCP(ctx, servers, true)
	if err != nil {
		return err
	}
	old := r.mcp
	previousTools := r.rootTools
	r.rootTools = append(slices.Clone(r.localTools), manager.Tools()...)
	next, err := r.buildRunner(r.llm)
	if err != nil {
		r.rootTools = previousTools
		_ = manager.Close()
		return err
	}
	for _, t := range old.Tools() {
		r.RevokeApprovals(t.Name())
	}
	r.mu.Lock()
	r.mcp, r.runner = manager, next
	r.mu.Unlock()
	if err := old.Close(); err != nil {
		r.log.Warn("close previous MCP connections", "error", err)
	}
	return nil
}
