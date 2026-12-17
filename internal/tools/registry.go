package tools

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
	"uuid"

	"github.com/zhimoe/mote/internal/protocol"
)

// Tool is the unified interface for built-in, MCP, plugin, browser, and codemode tools.
type Tool interface {
	Name() string
	Description() string
	Parameters() map[string]any
	RiskLevel() string
	ParallelSafe() bool
	Tainted() bool
	Execute(ctx context.Context, args map[string]any) (string, error)
}

// DiffPreviewer may be implemented by file-mutating tools to provide a unified diff for approval modals.
type DiffPreviewer interface {
	PreviewDiff(args map[string]any) string
}

// ConfirmationPolicy may be implemented by tools whose confirmation preference
// is configured independently of their side-effect risk level.
type ConfirmationPolicy interface {
	SkipConfirmation() bool
}

// EgressTool marks tools that can send data outside the local workspace, such
// as web requests, remote extensions, or browser automation. After untrusted
// content enters a turn, egress tools require fresh approval even in auto/yolo modes.
type EgressTool interface {
	Egress() bool
}

// FuncTool is a convenient struct-based Tool implementation.
type Output struct {
	Text   string
	Images []protocol.ImageAttachment
}
type StructuredTool interface {
	ExecuteOutput(context.Context, map[string]any) (Output, error)
}
type FuncTool struct {
	OutputFn    func(context.Context, map[string]any) (Output, error)
	ToolName    string
	ToolDesc    string
	ToolParams  map[string]any
	Risk        string
	Parallel    bool
	IsTainted   bool
	IsEgress    bool
	SkipConfirm bool
	PreviewFn   func(args map[string]any) string
	ExecuteFn   func(ctx context.Context, args map[string]any) (string, error)
}

func (f *FuncTool) Name() string               { return f.ToolName }
func (f *FuncTool) Description() string        { return f.ToolDesc }
func (f *FuncTool) Parameters() map[string]any { return f.ToolParams }
func (f *FuncTool) RiskLevel() string          { return cmp.Or(f.Risk, protocol.RiskExec) }
func (f *FuncTool) ParallelSafe() bool         { return f.Parallel }
func (f *FuncTool) Tainted() bool              { return f.IsTainted }
func (f *FuncTool) Egress() bool               { return f.IsEgress }
func (f *FuncTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	if f.OutputFn != nil {
		out, err := f.OutputFn(ctx, args)
		return out.Text, err
	}
	return f.ExecuteFn(ctx, args)
}
func (f *FuncTool) ExecuteOutput(ctx context.Context, args map[string]any) (Output, error) {
	if f.OutputFn != nil {
		return f.OutputFn(ctx, args)
	}
	text, err := f.Execute(ctx, args)
	return Output{Text: text}, err
}
func (f *FuncTool) PreviewDiff(args map[string]any) string {
	if f.PreviewFn != nil {
		return f.PreviewFn(args)
	}
	return ""
}
func (f *FuncTool) SkipConfirmation() bool { return f.SkipConfirm }

// Registry manages active and deferred tools with thread-safe lookup and dynamic activation.
type Registry struct {
	mu         sync.RWMutex
	active     map[string]Tool
	deferred   map[string]Tool
	extensions map[string]bool
}

func NewRegistry() *Registry {
	return &Registry{
		active:     make(map[string]Tool),
		deferred:   make(map[string]Tool),
		extensions: make(map[string]bool),
	}
}

// MustRegister is for fixed built-ins whose duplicate names are programming errors.
func (r *Registry) MustRegister(t Tool) {
	if err := r.Register(t); err != nil {
		panic(err)
	}
}

func (r *Registry) Register(t Tool) error {
	if t == nil || strings.TrimSpace(t.Name()) == "" {
		return fmt.Errorf("tool name required")
	}
	if _, err := protocol.ParseRiskLevel(t.RiskLevel()); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[t.Name()] != nil || r.deferred[t.Name()] != nil {
		return fmt.Errorf("tool name already registered: %s", t.Name())
	}
	r.active[t.Name()] = t
	return nil
}

// Defer moves registered active tools into the deferred catalog so they do not
// consume prompt tokens until activated for a turn via tool_search or Activate.
func (r *Registry) Defer(names ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		if t, ok := r.active[name]; ok {
			delete(r.active, name)
			r.deferred[name] = t
		}
	}
}

// Activate exposes named deferred tools within the calling turn scope only.
func (r *Registry) Activate(ctx context.Context, names ...string) {
	v := current(ctx)
	if v == nil || len(names) == 0 {
		return
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, name := range names {
		if r.deferred[name] != nil && Allowed(ctx, name) {
			v.activated[name] = true
		}
	}
}

type scopeKey struct{}
type scope struct {
	id        string
	allowed   []string
	mu        sync.RWMutex
	activated map[string]bool
}

func WithScope(ctx context.Context, id string, allowed []string) context.Context {
	return context.WithValue(ctx, scopeKey{}, &scope{id: id, allowed: allowed, activated: map[string]bool{}})
}
func current(ctx context.Context) *scope { v, _ := ctx.Value(scopeKey{}).(*scope); return v }
func SessionID(ctx context.Context) string {
	if v := current(ctx); v != nil {
		return v.id
	}
	return ""
}
func Allowed(ctx context.Context, name string) bool {
	v := current(ctx)
	return v == nil || v.allowed == nil || slices.Contains(v.allowed, name)
}

// ReplaceExtensions checks the entire batch before publication. A stale owner
// cannot remove another extension or an SDK replacement with the same name.
func (r *Registry) ReplaceExtensions(old, next []*FuncTool, deferred bool) error {
	return r.ReplaceCatalog(old, next, func(string) bool { return deferred })
}
func (r *Registry) ReplaceCatalog(old, next []*FuncTool, deferred func(string) bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	owned := make(map[string]*FuncTool, len(old))
	for _, tool := range old {
		owned[tool.Name()] = tool
	}
	seen := make(map[string]bool, len(next))
	for _, tool := range next {
		if tool == nil || strings.TrimSpace(tool.Name()) == "" {
			return fmt.Errorf("tool name required")
		}
		if _, err := protocol.ParseRiskLevel(tool.RiskLevel()); err != nil {
			return err
		}
		name := tool.Name()
		current := r.active[name]
		if current == nil {
			current = r.deferred[name]
		}
		if seen[name] || (current != nil && current != owned[name]) {
			return fmt.Errorf("tool name already registered: %s", name)
		}
		seen[name] = true
	}
	for name, t := range owned {
		if r.active[name] == t {
			delete(r.active, name)
			delete(r.extensions, name)
		}
		if r.deferred[name] == t {
			delete(r.deferred, name)
			delete(r.extensions, name)
		}
	}
	for _, tool := range next {
		dst := r.active
		if deferred(tool.Name()) {
			dst = r.deferred
		}
		dst[tool.Name()] = tool
		r.extensions[tool.Name()] = true
	}
	return nil
}

func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if t, ok := r.active[name]; ok {
		return t, true
	}
	t, ok := r.deferred[name]
	return t, ok
}

// Specs returns sorted ToolSpecs for all currently active tools.
func (r *Registry) Specs() []protocol.ToolSpec { return r.SpecsFor(context.Background()) }
func (r *Registry) SpecsFor(ctx context.Context) []protocol.ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	// Stable ordering keeps the built-in tool schema prefix byte-identical
	// across turns; extension and newly activated deferred tools are appended
	// as sorted suffixes so activation never reshuffles the prefix.
	var builtins, extensions, activated []Tool
	for name, t := range r.active {
		if r.extensions[name] {
			extensions = append(extensions, t)
		} else {
			builtins = append(builtins, t)
		}
	}
	if v := current(ctx); v != nil {
		v.mu.RLock()
		for name := range v.activated {
			if t := r.deferred[name]; t != nil {
				activated = append(activated, t)
			}
		}
		v.mu.RUnlock()
	}
	sortTools := func(items []Tool) {
		slices.SortFunc(items, func(a, b Tool) int { return cmp.Compare(a.Name(), b.Name()) })
	}
	sortTools(builtins)
	sortTools(extensions)
	sortTools(activated)
	visible := append(append(builtins, extensions...), activated...)
	out := make([]protocol.ToolSpec, 0, len(visible))
	for _, t := range visible {
		if !Allowed(ctx, t.Name()) {
			continue
		}
		out = append(out, protocol.ToolSpec{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  t.Parameters(),
		})
	}
	return out
}

// BuiltinSpecCount returns how many leading specs in SpecsFor are active
// built-in tools. It is used for prompt-prefix digests and diagnostics.
func (r *Registry) BuiltinSpecCount() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	n := 0
	for name := range r.active {
		if !r.extensions[name] {
			n++
		}
	}
	return n
}

// StableSpecsFor returns active built-in and extension tools without any
// per-turn activated deferred tools. Its serialized form is the stable tool
// prefix used for cache diagnostics.
func (r *Registry) StableSpecsFor(ctx context.Context) []protocol.ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var builtins, extensions []Tool
	for name, t := range r.active {
		if r.extensions[name] {
			extensions = append(extensions, t)
		} else {
			builtins = append(builtins, t)
		}
	}
	slices.SortFunc(builtins, func(a, b Tool) int { return cmp.Compare(a.Name(), b.Name()) })
	slices.SortFunc(extensions, func(a, b Tool) int { return cmp.Compare(a.Name(), b.Name()) })
	visible := append(builtins, extensions...)
	out := make([]protocol.ToolSpec, 0, len(visible))
	for _, t := range visible {
		if !Allowed(ctx, t.Name()) {
			continue
		}
		out = append(out, protocol.ToolSpec{Name: t.Name(), Description: t.Description(), Parameters: t.Parameters()})
	}
	return out
}

// ListNames returns all active and deferred tool names.
func (r *Registry) ListNames() (active []string, deferred []string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for k := range r.active {
		active = append(active, k)
	}
	for k := range r.deferred {
		deferred = append(deferred, k)
	}
	slices.Sort(active)
	slices.Sort(deferred)
	return active, deferred
}

// SearchAndActivate exposes matches only within the calling turn.
func (r *Registry) SearchAndActivate(ctx context.Context, query string, limit int) []protocol.ToolSpec {
	if limit <= 0 {
		limit = 10
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	matched := r.rankDeferred(ctx, strings.Fields(strings.ToLower(query)))
	if len(matched) > limit {
		matched = matched[:limit]
	}
	out := make([]protocol.ToolSpec, 0, len(matched))
	for _, t := range matched {
		if v := current(ctx); v != nil {
			v.mu.Lock()
			v.activated[t.Name()] = true
			v.mu.Unlock()
		}
		out = append(out, protocol.ToolSpec{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  t.Parameters(),
		})
	}
	return out
}

// NewToolSearchTool returns the built-in `tool_search` tool for lazy MCP/deferred tool discovery.
func NewToolSearchTool(reg *Registry) Tool {
	return &FuncTool{
		ToolName: "tool_search",
		ToolDesc: "Search and activate deferred tools (git_log, git_commit, update_plan, bash_output, kill_shell, web_search, web_fetch, browser, codemode, ask_question, spawn_agent, subagent tools, MCP) by keyword.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Keyword to search deferred tool names and descriptions"},
				"limit": map[string]any{"type": "integer", "description": "Maximum tools to activate (default 10)"},
			},
			"required": []string{"query"},
		},
		Risk:     protocol.RiskRead,
		Parallel: true,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			q, _ := args["query"].(string)
			limit := 10
			if f, ok := args["limit"].(float64); ok && f > 0 {
				limit = int(f)
			}
			activated := reg.SearchAndActivate(ctx, q, limit)
			if len(activated) == 0 {
				return "No matching deferred tools found.", nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Activated %d tool(s):\n", len(activated))
			for _, spec := range activated {
				fmt.Fprintf(&b, "- %s: %s\n", spec.Name, spec.Description)
			}
			return b.String(), nil
		},
	}
}

const maxInlineOutputBytes = 30 * 1024

// SpillOutput writes oversized tool output (>30KB) to disk and returns a head/tail preview.
func SpillOutput(dataDir, sessionID, content string) (string, string) {
	return SpillOutputLimit(dataDir, sessionID, content, maxInlineOutputBytes)
}

// SpillOutputLimit is SpillOutput with an explicit byte cap.
func SpillOutputLimit(dataDir, sessionID, content string, limit int) (string, string) {
	if limit <= 0 {
		limit = maxInlineOutputBytes
	}
	if len(content) <= limit {
		return content, ""
	}
	var spillPath string
	// Identifiers come from clients and model responses. Never use them as paths.
	if dataDir != "" && os.MkdirAll(dataDir, 0700) == nil {
		if root, err := os.OpenRoot(dataDir); err == nil {
			defer root.Close()
			dir := filepath.Join("tool-output", fmt.Sprintf("%x", sha256.Sum256([]byte(sessionID))))
			if root.MkdirAll(dir, 0700) == nil {
				path := filepath.Join(dir, uuid.New().String()+".txt")
				if f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600); err == nil {
					_, writeErr := f.WriteString(content)
					if closeErr := f.Close(); writeErr == nil && closeErr == nil {
						spillPath = filepath.Join(dataDir, path)
					} else {
						_ = root.Remove(path)
					}
				}
			}
		}
	}
	i := min(12000, max(1, limit/2))
	tailBytes := min(8000, max(0, limit-i-64))
	i = min(i, len(content))
	j := max(i, len(content)-tailBytes)
	for i > 0 && i < len(content) && !utf8.RuneStart(content[i]) {
		i--
	}
	for j < len(content) && !utf8.RuneStart(content[j]) {
		j++
	}
	head, tail := content[:i], content[j:]
	preview := fmt.Sprintf("%s\n\n... [truncated %d bytes; full output: %s] ...\n\n%s",
		head, len(content)-len(head)-len(tail), cmp.Or(spillPath, "(not saved)"), tail)
	return preview, spillPath
}
