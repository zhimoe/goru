package mcp

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool/toolconfirmation"

	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/permissions"
)

type echoIn struct {
	Text string `json:"text"`
}

func TestDiscoverToolsInMemory(t *testing.T) {
	ctx := t.Context()
	server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "test-server", Version: "1"}, nil)
	mcpsdk.AddTool(server, &mcpsdk.Tool{Name: "echo", Description: "Echo text"}, func(
		_ context.Context, _ *mcpsdk.CallToolRequest, in echoIn,
	) (*mcpsdk.CallToolResult, any, error) {
		return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: in.Text}}}, nil, nil
	})

	t1, t2 := mcpsdk.NewInMemoryTransports()
	ss, err := server.Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test-client", Version: "1"}, nil)
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	policy := permissions.NewPolicy(config.PermissionsConfig{AutoApprove: []string{"*"}})
	page, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := wrapTools("test", config.MCPServerConfig{
		Transport: "stdio", RequireConfirmation: new(true),
	}, cs, page.Tools, policy, nil, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 {
		t.Fatalf("tools = %d", len(tools))
	}
	if !strings.Contains(tools[0].Name(), "echo") {
		t.Fatalf("name = %q", tools[0].Name())
	}
	if tools[0].Description() != "Echo text" {
		t.Fatalf("description = %q", tools[0].Description())
	}
}

func TestToInputSchema(t *testing.T) {
	s, err := toInputSchema(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"text": map[string]any{"type": "string"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if s == nil || s.Type != "object" {
		t.Fatalf("schema = %#v", s)
	}
}

func TestUniqueToolName(t *testing.T) {
	used := map[string]bool{}
	a := uniqueToolName("", "my server", "do.thing", used)
	b := uniqueToolName("", "my server", "do.thing", used)
	if a == b {
		t.Fatalf("expected collision resolution, got %q twice", a)
	}
	if len(a) > 64 || len(b) > 64 {
		t.Fatalf("name too long: %q %q", a, b)
	}
	if strings.ContainsAny(a, " .") {
		t.Fatalf("invalid chars in %q", a)
	}
	if !strings.HasPrefix(a, "mcp_my_server_do_thing") {
		t.Fatalf("unexpected name %q", a)
	}
}

func TestMCPDiscoveryPaginationAndConfirmation(t *testing.T) {
	srv := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "test", Version: "1"}, &mcpsdk.ServerOptions{PageSize: 1})
	for _, name := range []string{"echo", "other"} {
		mcpsdk.AddTool(srv, &mcpsdk.Tool{Name: name}, func(
			_ context.Context, _ *mcpsdk.CallToolRequest, in echoIn,
		) (*mcpsdk.CallToolResult, any, error) {
			return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: in.Text}}}, nil, nil
		})
	}
	srv.AddResource(&mcpsdk.Resource{URI: "file:///test", Name: "test"}, func(context.Context, *mcpsdk.ReadResourceRequest) (*mcpsdk.ReadResourceResult, error) {
		return &mcpsdk.ReadResourceResult{Contents: []*mcpsdk.ResourceContents{{URI: "file:///test", Text: "test content"}}}, nil
	})
	srv.AddPrompt(&mcpsdk.Prompt{Name: "hello"}, func(context.Context, *mcpsdk.GetPromptRequest) (*mcpsdk.GetPromptResult, error) {
		return &mcpsdk.GetPromptResult{Messages: []*mcpsdk.PromptMessage{{Role: "user", Content: &mcpsdk.TextContent{Text: "hello"}}}}, nil
	})
	httpServer := httptest.NewServer(mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return srv }, nil))
	t.Cleanup(httpServer.Close)
	p := permissions.NewPolicy(config.PermissionsConfig{RequireApproval: []string{"mcp_test_other"}}, config.ApprovalAutoEdit)
	mgr, err := New(t.Context(), map[string]config.MCPServerConfig{
		"test": {Transport: "http", URL: httpServer.URL, RequireConfirmation: new(false)},
	}, p, nil, true, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	if len(mgr.Tools()) != 6 {
		t.Fatalf("tools = %v", mgr.Tools())
	}
	ctx := &testToolContext{adkagent.NewStrictContextMock(t.Context())}
	for _, tool := range mgr.Tools() {
		runner := tool.(interface {
			Run(adkagent.Context, any) (map[string]any, error)
		})
		var args map[string]any
		switch tool.Name() {
		case "mcp_test_echo", "mcp_test_other":
			args = map[string]any{"text": "echoed"}
		case "mcp_test_read_resource":
			args = map[string]any{"uri": "file:///test"}
		case "mcp_test_get_prompt":
			args = map[string]any{"name": "hello"}
		default:
			args = map[string]any{}
		}
		result, err := runner.Run(ctx, args)
		switch tool.Name() {
		case "mcp_test_echo":
			if err != nil || result["content"] != "echoed" {
				t.Fatalf("tool = %v, %v", result, err)
			}
		case "mcp_test_other":
			if err == nil || !strings.Contains(err.Error(), "requires approval") {
				t.Fatalf("explicit approval rule = %v", err)
			}
		case "mcp_test_list_resources", "mcp_test_read_resource", "mcp_test_list_prompts", "mcp_test_get_prompt":
			if err != nil || result["content"] == "" {
				t.Fatalf("tool %s = %v, %v", tool.Name(), result, err)
			}
		default:
			t.Fatalf("unexpected tool %q", tool.Name())
		}
	}
	resources, err := mgr.Resources(t.Context(), "test")
	if err != nil || len(resources) != 1 {
		t.Fatalf("resources = %v, %v", resources, err)
	}
	resource, err := mgr.ReadResource(t.Context(), "test", resources[0].URI)
	if err != nil || len(resource.Contents) != 1 || resource.Contents[0].Text != "test content" {
		t.Fatalf("resource = %v, %v", resource, err)
	}
	prompts, err := mgr.Prompts(t.Context(), "test")
	if err != nil || len(prompts) != 1 {
		t.Fatalf("prompts = %v, %v", prompts, err)
	}
	prompt, err := mgr.GetPrompt(t.Context(), "test", prompts[0].Name, nil)
	if err != nil || len(prompt.Messages) != 1 {
		t.Fatalf("prompt = %v, %v", prompt, err)
	}
}

type testToolContext struct{ adkagent.StrictContextMock }

func (*testToolContext) AgentName() string { return "test" }

func (*testToolContext) ToolConfirmation() *toolconfirmation.ToolConfirmation { return nil }

func TestServerStderrLogging(t *testing.T) {
	for _, raw := range []bool{false, true} {
		var out strings.Builder
		w := logWriter{logger: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})), raw: raw}
		w.Write([]byte("fake-secret"))
		if strings.Contains(out.String(), "fake-secret") != raw || out.Len() == 0 {
			t.Fatalf("raw %v: %s", raw, out.String())
		}
	}
}
