package mcp

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/permissions"
	"github.com/zhimoe/aglet/internal/textutil"
	"github.com/zhimoe/aglet/internal/version"
)

const (
	maxMCPResultBytes = 100 * 1024
	discoveryTimeout  = 15 * time.Second
	callTimeout       = 60 * time.Second
)

// Manager owns MCP client sessions and exposes their tools as ADK tools.
type Manager struct {
	tools    []tool.Tool
	sessions map[string]*mcpsdk.ClientSession
	closers  []io.Closer
}

// New connects to every enabled MCP server and discovers its tools.
func New(ctx context.Context, servers map[string]config.MCPServerConfig, policy *permissions.Policy, approver permissions.Approver, strict bool, logger *slog.Logger, reserved ...string) (*Manager, error) {
	if logger == nil {
		logger = slog.Default()
	}
	m := &Manager{sessions: make(map[string]*mcpsdk.ClientSession)}
	if policy == nil {
		policy = permissions.NewPolicy(config.PermissionsConfig{})
	}
	names := make([]string, 0, len(servers))
	for name, s := range servers {
		if s.IsEnabled() {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	type discovery struct {
		session *mcpsdk.ClientSession
		tools   []*mcpsdk.Tool
		err     error
	}
	results := make([]discovery, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			s := servers[name]
			timeout := time.Duration(s.ConnectTimeoutSec) * time.Second
			if timeout <= 0 {
				timeout = 10 * time.Second
			}
			connectCtx, cancel := context.WithTimeout(ctx, timeout)
			cs, err := connect(connectCtx, s, name, logger)
			cancel()
			if err != nil {
				results[i].err = err
				return
			}
			if caps := cs.InitializeResult().Capabilities; caps != nil && caps.Tools != nil {
				listCtx, cancel := context.WithTimeout(ctx, discoveryTimeout)
				defer cancel()
				for mt, err := range cs.Tools(listCtx, nil) {
					if err != nil {
						_ = cs.Close()
						results[i].err = err
						return
					}
					if mt != nil {
						results[i].tools = append(results[i].tools, mt)
					}
				}
			}
			results[i].session = cs
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		for _, result := range results {
			if result.session != nil {
				_ = result.session.Close()
			}
		}
		return nil, err
	}

	used := map[string]bool{}
	for _, name := range reserved {
		used[name] = true
	}
	var startupErr error
	for i, name := range names {
		result := results[i]
		if result.err == nil {
			session := result.session
			namesInUse := maps.Clone(used)
			tools, err := wrapTools(name, servers[name], session, result.tools, policy, approver, namesInUse)
			if err == nil {
				var additional []tool.Tool
				additional, err = m.capabilityTools(name, servers[name], session, policy, approver, namesInUse)
				tools = append(tools, additional...)
			}
			if err == nil {
				used = namesInUse
				m.sessions[name] = session
				m.closers = append(m.closers, session)
				m.tools = append(m.tools, tools...)
				logger.Info("mcp server connected", "server", name, "tools", len(tools))
				continue
			}
			_ = session.Close()
			result.err = err
		}
		if strict {
			startupErr = errors.Join(startupErr, fmt.Errorf("mcp server %s: %w", name, result.err))
		} else {
			logger.Warn("mcp server unavailable", "server", name, "error", result.err)
		}
	}
	if startupErr != nil {
		return nil, errors.Join(startupErr, m.Close())
	}
	return m, nil
}

func connect(ctx context.Context, s config.MCPServerConfig, name string, logger *slog.Logger) (*mcpsdk.ClientSession, error) {
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "aglet", Version: version.Version}, &mcpsdk.ClientOptions{Logger: logger})
	var transport mcpsdk.Transport
	switch s.Transport {
	case "stdio":
		cmd := exec.Command(s.Command, s.Args...)
		cmd.Env = os.Environ()
		cmd.Stderr = logWriter{logger: logger.With("server", name), raw: os.Getenv("AGLET_LOG_MCP_STDERR") == "1"}
		for k, v := range s.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		transport = &mcpsdk.CommandTransport{Command: cmd}
	case "sse":
		transport = &mcpsdk.SSEClientTransport{Endpoint: s.URL, HTTPClient: httpClient(s.Headers)}
	case "http":
		transport = &mcpsdk.StreamableClientTransport{Endpoint: s.URL, HTTPClient: httpClient(s.Headers)}
	default:
		return nil, fmt.Errorf("unsupported transport %q", s.Transport)
	}
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, err
	}
	return cs, nil
}

func httpClient(headers map[string]string) *http.Client {
	if len(headers) == 0 {
		return http.DefaultClient
	}
	return &http.Client{Transport: &headerRoundTripper{base: http.DefaultTransport, headers: headers}}
}

type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	for k, v := range h.headers {
		r.Header.Set(k, v)
	}
	return h.base.RoundTrip(r)
}

type logWriter struct {
	logger *slog.Logger
	raw    bool
}

func (w logWriter) Write(p []byte) (int, error) {
	if w.raw {
		w.logger.Debug("mcp stderr", "output", textutil.ClipBytes(strings.TrimSpace(string(p)), 4096, "..."))
	} else {
		w.logger.Debug("mcp stderr", "bytes", len(p))
	}
	return len(p), nil
}

func wrapTools(serverName string, s config.MCPServerConfig, cs *mcpsdk.ClientSession, discovered []*mcpsdk.Tool, policy *permissions.Policy, approver permissions.Approver, used map[string]bool) ([]tool.Tool, error) {
	var out []tool.Tool
	for _, mt := range discovered {
		name := uniqueToolName(s.ToolPrefix, serverName, mt.Name, used)
		schema, err := toInputSchema(mt.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("tool %s schema: %w", mt.Name, err)
		}
		desc := mt.Description
		if desc == "" {
			desc = fmt.Sprintf("MCP tool %s from server %s", mt.Name, serverName)
		}
		mcpName := mt.Name
		server := serverName
		defaultAllow := !s.NeedsConfirmation()
		handler := func(ctx adkagent.Context, args map[string]any) (map[string]any, error) {
			if args == nil {
				args = map[string]any{}
			}
			summary := fmt.Sprintf("%s/%s", server, mcpName)
			if err := policy.Authorize(ctx, permissions.ApprovalRequest{
				ToolName: name, Server: server, Agent: ctx.AgentName(), Summary: summary, Args: args, DefaultAllow: defaultAllow,
			}, approver); err != nil {
				return nil, err
			}
			callCtx, cancel := context.WithTimeout(ctx, callTimeout)
			defer cancel()
			callRes, err := cs.CallTool(callCtx, &mcpsdk.CallToolParams{Name: mcpName, Arguments: args})
			if err != nil {
				return nil, err
			}
			text := formatContent(callRes)
			text, truncated := textutil.Bytes(text, maxMCPResultBytes, textutil.Truncation)
			return map[string]any{
				"content":   text,
				"is_error":  callRes.IsError,
				"truncated": truncated,
			}, nil
		}
		t, err := functiontool.New[map[string]any, map[string]any](functiontool.Config{
			Name:        name,
			Description: desc,
			InputSchema: schema,
		}, handler)
		if err != nil {
			return nil, fmt.Errorf("tool %s: %w", mt.Name, err)
		}
		out = append(out, t)
	}
	return out, nil
}

func toInputSchema(v any) (*jsonschema.Schema, error) {
	if v == nil {
		return &jsonschema.Schema{Type: "object"}, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func uniqueToolName(prefix, server, toolName string, used map[string]bool) string {
	if prefix == "" {
		prefix = "mcp"
	}
	raw := prefix + "_" + server + "_" + toolName
	sanitized := sanitizeName(raw)
	if len(sanitized) > 64 {
		sum := sha1.Sum([]byte(sanitized))
		suffix := hex.EncodeToString(sum[:4])
		sanitized = sanitized[:55] + "_" + suffix
	}
	if used[sanitized] {
		base := sanitized[:min(len(sanitized), 55)]
		for suffix := 0; ; suffix++ {
			sum := sha1.Sum(fmt.Appendf(nil, "%s/%d", raw, suffix))
			sanitized = base + "_" + hex.EncodeToString(sum[:4])
			if !used[sanitized] {
				break
			}
		}
	}
	used[sanitized] = true
	return sanitized
}

func sanitizeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "mcp_tool"
	}
	return out
}

func formatContent(res *mcpsdk.CallToolResult) string {
	if res == nil {
		return ""
	}
	var parts []string
	for _, c := range res.Content {
		switch v := c.(type) {
		case *mcpsdk.TextContent:
			parts = append(parts, v.Text)
		case *mcpsdk.ResourceLink:
			parts = append(parts, fmt.Sprintf("[resource %s %s]", v.Name, v.URI))
		default:
			b, err := json.Marshal(c)
			if err != nil {
				parts = append(parts, fmt.Sprintf("%v", c))
			} else {
				parts = append(parts, string(b))
			}
		}
	}
	if len(parts) == 0 && res.StructuredContent != nil {
		b, err := json.Marshal(res.StructuredContent)
		if err == nil {
			parts = append(parts, string(b))
		}
	}
	return strings.Join(parts, "\n")
}

func (m *Manager) Tools() []tool.Tool {
	out := make([]tool.Tool, len(m.tools))
	copy(out, m.tools)
	return out
}

func (m *Manager) Close() error {
	var errs []error
	for _, c := range m.closers {
		if err := c.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	m.closers = nil
	clear(m.sessions)
	return errors.Join(errs...)
}
