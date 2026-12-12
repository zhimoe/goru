package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/tools"
)

func TestHTTPToolLifecycle(t *testing.T) {
	srv := sdk.NewServer(&sdk.Implementation{Name: "local", Version: "1"}, nil)
	started := make(chan struct{})
	type input struct {
		Block bool `json:"block,omitempty"`
	}
	sdk.AddTool(srv, &sdk.Tool{Name: "lookup"}, func(ctx context.Context, _ *sdk.CallToolRequest, in input) (*sdk.CallToolResult, any, error) {
		if in.Block {
			close(started)
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(3 * time.Second):
				return nil, nil, context.DeadlineExceeded
			}
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "fixture"}}}, nil, nil
	})
	httpSrv := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil))
	defer httpSrv.Close()
	reg := tools.NewRegistry()
	cfg := config.MCPServerConfig{URL: httpSrv.URL, Transport: "http", Enabled: true, Deferred: true}
	configs := map[string]config.MCPServerConfig{"local": cfg}
	mgr := NewManager(reg, nil, configs)
	defer mgr.Close()
	ctx := tools.WithScope(t.Context(), "s", nil)
	if st := mgr.ConnectAll(ctx); len(st) != 1 || !st[0].Connected {
		t.Fatal(st)
	}
	if len(reg.SpecsFor(ctx)) != 0 || len(reg.SearchAndActivate(ctx, "lookup", 1)) != 1 || len(reg.SpecsFor(ctx)) != 1 {
		t.Fatal("activation")
	}
	const name = "mcp__local__lookup"
	tool, ok := reg.Get(name)
	if !ok {
		t.Fatal(name)
	}
	check := func() {
		t.Helper()
		out, err := tool.Execute(ctx, map[string]any{})
		if err != nil || !strings.Contains(out, "fixture") {
			t.Fatal(out, err)
		}
	}
	check()
	blocked, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := tool.Execute(blocked, map[string]any{"block": true}); result <- err }()
	select {
	case <-started:
		cancel()
	case <-time.After(2 * time.Second):
		t.Fatal("no call")
	}
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("ignored cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("call blocked")
	}
	bad := cfg
	bad.URL = "://"
	configs["local"] = bad
	if mgr.Reload(ctx)[0].Connected {
		t.Fatal("accepted bad server")
	}
	check()
	configs["local"] = cfg
	if st := mgr.Reload(ctx); !st[0].Connected {
		t.Fatal(st)
	}
	if _, err := tool.Execute(ctx, nil); err == nil {
		t.Fatal("old tool active")
	}
	mgr.Close()
	if _, ok := reg.Get(name); ok {
		t.Fatal("tool survived close")
	}
}
