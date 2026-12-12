package mcp

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/proc"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/sandbox"
	"github.com/zhimoe/goru/internal/tools"
)

// ServerStatus reports the connection status of one configured MCP server.
type ServerStatus struct {
	Name      string `json:"name"`
	Transport string `json:"transport"`
	Connected bool   `json:"connected"`
	ToolCount int    `json:"tool_count"`
	Error     string `json:"error,omitempty"`
}

type managedServer struct {
	name    string
	cfg     config.MCPServerConfig
	session *mcpsdk.ClientSession
	tools   []*tools.FuncTool
	err     string
}

// Manager manages MCP server connections, tool registration, resources, prompts, and hot reload.
type Manager struct {
	mu       sync.RWMutex
	registry *tools.Registry
	sandbox  *sandbox.Sandbox
	configs  map[string]config.MCPServerConfig
	servers  map[string]*managedServer
}

func NewManager(reg *tools.Registry, sb *sandbox.Sandbox, cfgs map[string]config.MCPServerConfig) *Manager {
	return &Manager{
		registry: reg,
		sandbox:  sb,
		configs:  cfgs,
		servers:  make(map[string]*managedServer),
	}
}

// ConnectAll connects all enabled MCP servers and registers their tools into the registry.
func (m *Manager) ConnectAll(ctx context.Context) []ServerStatus {
	m.mu.Lock()
	cfgs := m.configs
	m.mu.Unlock()

	var statuses []ServerStatus
	for _, name := range slices.Sorted(maps.Keys(cfgs)) {
		cfg := cfgs[name]
		if !cfg.Enabled {
			continue
		}
		st := m.connectOne(ctx, name, cfg)
		statuses = append(statuses, st)
	}
	return statuses
}

func (m *Manager) connectOne(ctx context.Context, name string, cfg config.MCPServerConfig) ServerStatus {
	timeout := time.Duration(cmp.Or(cfg.TimeoutSec, 15)) * time.Second
	connCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "goru", Version: "2.0.0"}, nil)
	var transport mcpsdk.Transport
	switch strings.ToLower(cmp.Or(cfg.Transport, "stdio")) {
	case "http", "streamable-http", "sse":
		httpClient := &http.Client{
			Transport: headerRoundTripper{base: http.DefaultTransport, headers: cfg.Headers},
		}
		transport = &mcpsdk.StreamableClientTransport{
			Endpoint:   cfg.URL,
			HTTPClient: httpClient,
		}
	default: // stdio
		var cmd *exec.Cmd
		var err error
		if m.sandbox != nil {
			cmd, err = m.sandbox.Command(context.Background(), cfg.Command, cfg.Args...)
		} else {
			cmd = exec.Command(cfg.Command, cfg.Args...)
		}
		if err != nil {
			return m.recordFailure(name, cfg, err)
		}
		proc.ConfigureGroup(cmd)
		if len(cfg.Env) > 0 {
			cmd.Env = append(os.Environ(), formatEnv(cfg.Env)...)
		}
		transport = &mcpsdk.CommandTransport{Command: cmd}
	}

	session, err := client.Connect(connCtx, transport, nil)
	if err != nil {
		return m.recordFailure(name, cfg, err)
	}

	toolRes, err := session.ListTools(connCtx, &mcpsdk.ListToolsParams{})
	if err != nil {
		_ = session.Close()
		return m.recordFailure(name, cfg, err)
	}

	ms := &managedServer{name: name, cfg: cfg, session: session}
	for _, t := range toolRes.Tools {
		if slices.Contains(cfg.DisabledTools, t.Name) {
			continue
		}
		fullName := fmt.Sprintf("mcp__%s__%s", sanitizeName(name), sanitizeName(t.Name))
		params := map[string]any{"type": "object", "properties": map[string]any{}}
		if t.InputSchema != nil {
			if raw, err := json.Marshal(t.InputSchema); err == nil {
				_ = json.Unmarshal(raw, &params)
			}
		}
		origToolName := t.Name
		ft := &tools.FuncTool{
			ToolName:    fullName,
			ToolDesc:    fmt.Sprintf("[MCP:%s] %s", name, t.Description),
			ToolParams:  params,
			Risk:        ClassifyToolRisk(t),
			Parallel:    false,
			IsTainted:   true,
			SkipConfirm: !cfg.RequireConfirmation,
			ExecuteFn: func(execCtx context.Context, args map[string]any) (string, error) {
				res, err := session.CallTool(execCtx, &mcpsdk.CallToolParams{
					Name:      origToolName,
					Arguments: args,
				})
				if err != nil {
					return "", err
				}
				return renderCallResult(res)
			},
		}
		ms.tools = append(ms.tools, ft)
	}
	if err := m.registry.ReplaceExtensions(nil, ms.tools, cfg.Deferred); err != nil {
		_ = session.Close()
		return m.recordFailure(name, cfg, err)
	}

	m.mu.Lock()
	m.servers[name] = ms
	m.mu.Unlock()

	return ServerStatus{
		Name:      name,
		Transport: cmp.Or(cfg.Transport, "stdio"),
		Connected: true,
		ToolCount: len(ms.tools),
	}
}

// ClassifyToolRisk classifies an MCP tool's side-effect level conservatively.
// Unknown or unannotated tools default to RiskExec and are never downgraded by confirmation settings.
func ClassifyToolRisk(t *mcpsdk.Tool) string {
	if t == nil || t.Annotations == nil {
		return protocol.RiskExec
	}
	if t.Annotations.ReadOnlyHint {
		return protocol.RiskRead
	}
	if t.Annotations.DestructiveHint != nil && !*t.Annotations.DestructiveHint {
		return protocol.RiskWrite
	}
	return protocol.RiskExec
}

func (m *Manager) recordFailure(name string, cfg config.MCPServerConfig, err error) ServerStatus {
	m.mu.Lock()
	m.servers[name] = &managedServer{name: name, cfg: cfg, err: err.Error()}
	m.mu.Unlock()
	return ServerStatus{
		Name:      name,
		Transport: cmp.Or(cfg.Transport, "stdio"),
		Connected: false,
		Error:     err.Error(),
	}
}

// Reload disconnects all MCP servers, removes their tools, and reconnects.
func (m *Manager) Reload(ctx context.Context) []ServerStatus {
	m.Close()
	return m.ConnectAll(ctx)
}

// Close shuts down all MCP sessions and unregisters their tools.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ms := range m.servers {
		if ms.session != nil {
			_ = ms.session.Close()
		}
		_ = m.registry.ReplaceExtensions(ms.tools, nil, false)
	}
	clear(m.servers)
}

// Status returns current statuses for all MCP servers.
func (m *Manager) Status() []ServerStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ServerStatus, 0, len(m.servers))
	for _, ms := range m.servers {
		out = append(out, ServerStatus{
			Name:      ms.name,
			Transport: cmp.Or(ms.cfg.Transport, "stdio"),
			Connected: ms.session != nil && ms.err == "",
			ToolCount: len(ms.tools),
			Error:     ms.err,
		})
	}
	slices.SortFunc(out, func(a, b ServerStatus) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func renderCallResult(res *mcpsdk.CallToolResult) (string, error) {
	if res == nil {
		return "", fmt.Errorf("MCP returned no result")
	}
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcpsdk.TextContent); ok {
			parts = append(parts, tc.Text)
		} else if b, err := json.Marshal(c); err == nil {
			parts = append(parts, string(b))
		}
	}
	text := strings.Join(parts, "\n")
	if res.IsError {
		return "", fmt.Errorf("MCP tool failed: %s", text)
	}
	return text, nil
}

func sanitizeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func formatEnv(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	for k, v := range h.headers {
		clone.Header.Set(k, v)
	}
	return h.base.RoundTrip(clone)
}
