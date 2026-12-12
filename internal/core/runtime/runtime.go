package runtime

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"uuid"

	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/instructions"
	"github.com/zhimoe/goru/internal/llm"
	"github.com/zhimoe/goru/internal/mcp"
	"github.com/zhimoe/goru/internal/plugins"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/sandbox"
	"github.com/zhimoe/goru/internal/security"
	"github.com/zhimoe/goru/internal/skills"
	"github.com/zhimoe/goru/internal/store"
	"github.com/zhimoe/goru/internal/tools"
	"github.com/zhimoe/goru/internal/tools/browser"
	"github.com/zhimoe/goru/internal/tools/codemode"
	"github.com/zhimoe/goru/internal/tools/coding"
	"github.com/zhimoe/goru/internal/tools/web"
	"github.com/zhimoe/goru/internal/workspace"
)

// Options configures Runtime creation.
type Options struct {
	Workspace      string
	ConfigPath     string
	Provider       string
	Model          string
	APIKey         string
	ApprovalMode   string
	SandboxMode    string
	NoNetwork      bool
	InMemoryStore  bool
	TrustProject   bool
	DisableMCP     bool
	DisableTools   bool
	EnableFiles    bool
	HTTPClient     *http.Client
	CustomProvider llm.Provider
}

// DoctorReport summarizes runtime health and capability checks.
type DoctorReport struct {
	Workspace        string               `json:"workspace"`
	TrustedWorkspace bool                 `json:"trusted_workspace"`
	Provider         string               `json:"provider"`
	Model            string               `json:"model"`
	APIKeyConfigured bool                 `json:"api_key_configured"`
	ApprovalMode     string               `json:"approval_mode"`
	Sandbox          sandbox.Status       `json:"sandbox"`
	BrowserAvailable bool                 `json:"browser_available"`
	BrowserPath      string               `json:"browser_path,omitempty"`
	FilesEnabled     bool                 `json:"files_enabled"`
	ActiveTools      int                  `json:"active_tools"`
	DeferredTools    int                  `json:"deferred_tools"`
	SkillsCount      int                  `json:"skills_count"`
	Plugins          []plugins.PluginInfo `json:"plugins,omitempty"`
	MCPServers       []mcp.ServerStatus   `json:"mcp_servers,omitempty"`
}

// Runtime owns all wired Goru subsystems for a workspace/process.
type Runtime struct {
	skillTools   []*tools.FuncTool
	mu           sync.RWMutex
	Config       config.Config
	Credentials  *config.Credentials
	Store        store.Store
	Registry     *tools.Registry
	Policy       *security.PolicyEngine
	Redactor     *security.Redactor
	Auditor      *security.Auditor
	Sandbox      *sandbox.Sandbox
	Shells       *coding.ShellManager
	MCP          *mcp.Manager
	Plugins      *plugins.Manager
	Skills       *skills.Manager
	Commands     map[string]instructions.CustomCommand
	Subagents    map[string]instructions.SubagentProfile
	Engine       *engine.Engine
	Trusted      bool
	httpClient   *http.Client
	filesEnabled bool
	disableMCP   bool
	disableTools bool
	reloadMu     sync.Mutex
}

type sessionCtxKey struct{}
type turnCtxKey struct{}

type turnContext struct {
	allowed      []string
	sessionID    string
	approvalHook protocol.ApprovalHook
	askHook      protocol.AskHook
	onPlanUpdate func(sessionID string, items []protocol.PlanItem)
	readOnly     bool
	depth        int
}

func withTurnContext(ctx context.Context, tc turnContext) context.Context {
	ctx = context.WithValue(ctx, sessionCtxKey{}, tc.sessionID)
	return context.WithValue(ctx, turnCtxKey{}, tc)
}

func turnContextFrom(ctx context.Context) turnContext {
	if tc, ok := ctx.Value(turnCtxKey{}).(turnContext); ok {
		return tc
	}
	return turnContext{sessionID: sessionIDFromCtx(ctx)}
}

// WithSessionID attaches the active session ID to context for tools like file snapshots and ask_question.
func WithSessionID(ctx context.Context, sessionID string) context.Context {
	return context.WithValue(ctx, sessionCtxKey{}, sessionID)
}

func sessionIDFromCtx(ctx context.Context) string {
	if tc, ok := ctx.Value(turnCtxKey{}).(turnContext); ok && tc.sessionID != "" {
		return tc.sessionID
	}
	if v, ok := ctx.Value(sessionCtxKey{}).(string); ok {
		return v
	}
	return ""
}

// New constructs and initializes a complete Goru Runtime.
func New(ctx context.Context, opts Options) (*Runtime, error) {
	absWS, err := filepath.Abs(opts.Workspace)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace: %w", err)
	}
	trusted := opts.TrustProject || security.IsWorkspaceTrusted(absWS)

	cfg, creds, err := config.Load(absWS, opts.ConfigPath, trusted)
	if err != nil {
		return nil, err
	}
	if opts.ApprovalMode != "" {
		cfg.Permissions.Mode = opts.ApprovalMode
	}
	if opts.SandboxMode != "" {
		cfg.Sandbox.Mode = opts.SandboxMode
	}
	if opts.NoNetwork {
		cfg.Sandbox.NoNetwork = true
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	var st store.Store
	if opts.InMemoryStore {
		st = store.NewMemory()
	} else {
		st, err = store.NewWorkspaceSQLite(cfg.SessionDB, absWS)
		if err != nil {
			return nil, fmt.Errorf("init sqlite store: %w", err)
		}
	}

	redactor := security.NewRedactor(creds.AllSecretValues()...)
	pol := security.NewPolicyEngine(absWS, cfg.Permissions)
	sb := sandbox.New(absWS, cfg.Sandbox)
	auditor := &security.Auditor{
		Store:       st,
		Redactor:    redactor,
		SandboxMode: cfg.Sandbox.Mode,
	}

	provName, prof := cfg.ActiveProfile(opts.Provider)
	if opts.Model != "" {
		prof.Model = opts.Model
	}
	apiKey := cmp.Or(opts.APIKey, cfg.ResolveAPIKey(creds, provName))

	redactor.AddSecrets(apiKey)
	var prov llm.Provider
	if opts.CustomProvider != nil {
		prov = opts.CustomProvider
	} else if apiKey != "" {
		prov, err = llm.NewProvider(prof, apiKey, opts.HTTPClient)
		if err != nil {
			_ = st.Close()
			return nil, err
		}
	}

	reg := tools.NewRegistry()
	shells := coding.NewShellManager()
	mcpMgr := mcp.NewManager(reg, sb, cfg.MCPServers)
	plugMgr := plugins.NewManager(cfg.Plugins, reg, absWS, trusted, nil)
	skillsMgr := skills.Discover(absWS, cfg.SkillsDirs, trusted)
	cmds := instructions.LoadCustomCommands(absWS, trusted)
	subagents := instructions.LoadSubagentProfiles(absWS, trusted)

	rt := &Runtime{
		Config:       cfg,
		Credentials:  creds,
		Store:        st,
		Registry:     reg,
		Policy:       pol,
		Redactor:     redactor,
		Auditor:      auditor,
		Sandbox:      sb,
		Shells:       shells,
		MCP:          mcpMgr,
		Plugins:      plugMgr,
		Skills:       skillsMgr,
		Commands:     cmds,
		Subagents:    subagents,
		Trusted:      trusted,
		httpClient:   opts.HTTPClient,
		filesEnabled: opts.EnableFiles && !opts.DisableTools, disableMCP: opts.DisableMCP, disableTools: opts.DisableTools,
	}

	rt.Engine = engine.New(engine.Dependencies{
		Config:       cfg,
		Provider:     prov,
		ProviderName: provName,
		Model:        prof.Model,
		SystemPrompt: rt.buildSystemPrompt(),
		Store:        st,
		Registry:     reg,
		Policy:       pol,
		Redactor:     redactor,
		Auditor:      auditor,
		Plugins:      plugMgr,
	})

	if !opts.DisableTools {
		rt.registerBuiltinTools()
	}
	if cfg.Plugins.Enabled && !opts.DisableTools {
		for _, info := range plugMgr.LoadAll() {
			if info.Error != "" {
				_ = rt.Close()
				return nil, fmt.Errorf("load plugin %s: %s", info.Path, info.Error)
			}
		}
	}
	if !opts.DisableTools && !opts.DisableMCP && len(cfg.MCPServers) > 0 {
		mcpMgr.ConnectAll(ctx)
	}

	return rt, nil
}

func (r *Runtime) registerBuiltinTools() {
	codingOpts := coding.Options{Sandbox: r.Sandbox,
		Workspace: r.Config.Workspace,
		Journal: func(ctx context.Context, changes []workspace.Change, apply func() error) error {
			return r.Engine.Journal(ctx, sessionIDFromCtx(ctx), changes, apply)
		},
		OnPlanUpdate: func(ctx context.Context, items []protocol.PlanItem) {
			tc := turnContextFrom(ctx)
			if state := engine.CurrentTurn(ctx); state != nil {
				state.Send(protocol.EventPlanUpdated, map[string]any{"items": items})
			} else if tc.onPlanUpdate != nil {
				tc.onPlanUpdate(tc.sessionID, items)
			}
		},
	}

	coding.RegisterFilesystem(r.Registry, codingOpts)
	if r.filesEnabled {
		r.registerArtifactTool()
	}
	coding.RegisterSearch(r.Registry, r.Config.Workspace)
	coding.RegisterShell(r.Registry, r.Config.Workspace, r.Sandbox, r.Shells)
	coding.RegisterGitAndPlan(r.Registry, codingOpts)
	web.Register(r.Registry, r.Config.Web, r.Config.Permissions.AllowPrivateNet)
	browser.Register(r.Registry, r.Config.Web, r.Config.Workspace, r.Config.Permissions.AllowPrivateNet, sessionIDFromCtx, r.Sandbox)
	r.skillTools = r.Skills.Tools()
	if err := r.Registry.ReplaceExtensions(nil, r.skillTools, false); err != nil {
		panic(err)
	}
	r.Registry.Register(tools.NewToolSearchTool(r.Registry))

	// Register MoeJS codemode tool routed through Engine.ExecuteToolGate.
	codemode.Register(r.Registry, func(ctx context.Context, toolName string, args map[string]any) (string, error) {
		tc := turnContextFrom(ctx)
		state := engine.CurrentTurn(ctx)
		if state == nil || state.Exhausted() {
			return "", fmt.Errorf("no active turn with available budget")
		}
		res, _ := r.Engine.ExecuteToolGate(ctx, tc.sessionID, state.ID, protocol.ToolCall{
			ID:        "codemode-" + uuid.New().String(),
			Name:      toolName,
			Arguments: args,
		}, tc.readOnly, tc.approvalHook, state.Send)
		if res.IsError {
			return "", fmt.Errorf("%s", res.Content)
		}
		return security.StripUntrustedFrame(res.Content), nil
	}, r.Config.Plugins.MemoryLimitMB)

	r.Registry.Register(&tools.FuncTool{
		ToolName: "ask_question",
		ToolDesc: "Ask the user a clarifying question (optionally with multiple-choice options) and wait for their answer.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"question": map[string]any{"type": "string", "description": "Question to ask the user"},
				"options":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional choices"},
			},
			"required": []string{"question"},
		},
		Risk:     protocol.RiskRead,
		Parallel: false,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			q, _ := args["question"].(string)
			var opts []string
			if raw, ok := args["options"].([]any); ok {
				for _, item := range raw {
					if s, ok := item.(string); ok {
						opts = append(opts, s)
					}
				}
			}
			tc := turnContextFrom(ctx)
			if tc.askHook == nil {
				return "", fmt.Errorf("ask_question unavailable in non-interactive mode")
			}
			resp, err := tc.askHook.Ask(ctx, protocol.AskRequest{
				ID:        uuid.New().String(),
				SessionID: tc.sessionID,
				Question:  q,
				Options:   opts,
			})
			if err != nil {
				return "", err
			}
			return resp.Answer, nil
		},
	})

	r.Registry.Register(&tools.FuncTool{
		ToolName: "spawn_agent",
		ToolDesc: "Delegate a focused subtask to a subagent profile (e.g., general, explore, reviewer) and return its final report.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"profile": map[string]any{"type": "string", "description": "Subagent profile name (default: general)"},
				"task":    map[string]any{"type": "string", "description": "Clear task prompt for the subagent"},
			},
			"required": []string{"task"},
		},
		Risk:     protocol.RiskRead,
		Parallel: false,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			profName, _ := args["profile"].(string)
			taskPrompt, _ := args["task"].(string)
			if strings.TrimSpace(taskPrompt) == "" {
				return "", fmt.Errorf("task is required")
			}
			parentTC := turnContextFrom(ctx)
			nextDepth := parentTC.depth + 1
			maxDepth := r.Config.Agent.MaxSubagentDepth
			if nextDepth > maxDepth {
				return "", fmt.Errorf("subagent max depth (%d) exceeded", maxDepth)
			}

			r.mu.RLock()
			prof, ok := r.Subagents[cmp.Or(profName, "general")]
			r.mu.RUnlock()
			if !ok || prof.MaxTurns < 0 {
				return "", fmt.Errorf("unknown or invalid subagent profile %q", profName)
			}
			parent := engine.CurrentTurn(ctx)
			if parent == nil || parent.Exhausted() {
				return "", fmt.Errorf("no active turn with available budget")
			}
			allowed := prof.AllowedTools
			if parentTC.allowed != nil {
				allowed = []string{}
				for _, name := range parentTC.allowed {
					if prof.AllowedTools == nil || slices.Contains(prof.AllowedTools, name) {
						allowed = append(allowed, name)
					}
				}
			}
			childReadOnly := parentTC.readOnly || prof.ReadOnly
			childID := "sub-" + uuid.New().String()[:8]
			if _, err := r.Engine.EnsureSession(ctx, childID, "Subagent: "+prof.Name, parentTC.sessionID, prof.Name); err != nil {
				return "", err
			}

			var finalBuf strings.Builder
			childCtx := withTurnContext(ctx, turnContext{
				sessionID: childID, allowed: allowed,
				approvalHook: parentTC.approvalHook,
				askHook:      parentTC.askHook,
				onPlanUpdate: parentTC.onPlanUpdate,
				readOnly:     childReadOnly,
				depth:        nextDepth,
			})
			child, err := r.Engine.RunTurn(childCtx, engine.TurnInput{
				SessionID:    childID,
				Prompt:       taskPrompt,
				SystemExtra:  prof.SystemPrompt,
				ApprovalHook: parentTC.approvalHook,
				AskHook:      parentTC.askHook,
				ReadOnly:     childReadOnly,
				MaxTurns:     cmp.Or(prof.MaxTurns, 15), Model: prof.Model, AllowedTools: allowed,
				Depth: nextDepth,
			}, func(ev protocol.Event) {
				switch ev.Type {
				case protocol.EventToolCallStart, protocol.EventToolCallResult, protocol.EventError, protocol.EventUsage, protocol.EventPlanUpdated, protocol.EventNotice:
					ev.Payload["subagent_id"] = childID
					ev.Payload["depth"] = nextDepth
					ev.Payload["subagent_turn_id"] = ev.TurnID
					parent.Send(ev.Type, ev.Payload)
				}
				if ev.Type == protocol.EventTextDelta {
					if s, ok := ev.Payload["text"].(string); ok {
						finalBuf.WriteString(s)
					}
				}
			})
			parent.Account(child.Usage)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("[Subagent %s (%s)]\n%s", prof.Name, childID, strings.TrimSpace(finalBuf.String())), nil
		},
	})
}

func (r *Runtime) buildSystemPrompt() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.buildSystemPromptLocked()
}

func (r *Runtime) buildSystemPromptLocked() string {
	var b strings.Builder
	b.WriteString("You are Goru, a capable AI coding and business automation agent.\n")
	b.WriteString("Workspace: " + r.Config.Workspace + "\n")
	b.WriteString("Be concise, accurate, and verify changes with tools before concluding.\n")

	if r.Config.Agent.SystemPromptFile != "" {
		if data, err := os.ReadFile(config.ExpandHome(r.Config.Agent.SystemPromptFile)); err == nil && len(data) > 0 {
			b.WriteString("\n" + strings.TrimSpace(string(data)) + "\n")
		}
	}
	if r.Trusted {
		if proj := instructions.LoadProjectInstructions(r.Config.Workspace); proj != "" {
			b.WriteString("\n# Project Instructions\n" + proj + "\n")
		}
	}
	if skillSummary := r.Skills.PromptSummary(); skillSummary != "" {
		b.WriteString("\n" + skillSummary + "\n")
	}
	return b.String()
}

// RunTurn runs an agent turn on the Runtime, binding immutable per-turn callbacks and session identity into ctx.
func (r *Runtime) RunTurn(ctx context.Context, in engine.TurnInput, emit func(protocol.Event)) (protocol.TurnTrace, error) {
	sessionID := strings.TrimSpace(in.SessionID)
	if sessionID == "" {
		sessionID = uuid.New().String()
	}
	in.SessionID = sessionID

	var onPlan func(string, []protocol.PlanItem)
	if emit != nil {
		onPlan = func(sid string, items []protocol.PlanItem) {
			emit(protocol.Event{
				SessionID: sid,
				Type:      protocol.EventPlanUpdated,
				Payload:   map[string]any{"items": items},
			})
		}
	}

	turnCtx := withTurnContext(ctx, turnContext{
		sessionID: sessionID, allowed: in.AllowedTools,
		approvalHook: in.ApprovalHook,
		askHook:      in.AskHook,
		onPlanUpdate: onPlan,
		readOnly:     in.ReadOnly,
		depth:        in.Depth,
	})
	return r.Engine.RunTurn(turnCtx, in, emit)
}

// SwitchModel switches the active provider and/or model at runtime.
func (r *Runtime) SwitchModel(providerName, model string) error {
	return r.switchModel("", providerName, model)
}
func (r *Runtime) SwitchSessionModel(id, providerName, model string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("session_id required")
	}
	return r.switchModel(id, providerName, model)
}
func (r *Runtime) switchModel(id, providerName, model string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	curProv, _ := r.Engine.SessionModel(id)
	targetProv := cmp.Or(providerName, curProv)
	name, prof := r.Config.ActiveProfile(targetProv)
	if model != "" {
		prof.Model = model
	}
	apiKey := r.Config.ResolveAPIKey(r.Credentials, name)
	if apiKey == "" {
		return fmt.Errorf("no API key configured for provider %q (run `goru login`)", name)
	}
	r.Redactor.AddSecrets(apiKey)
	prov, err := llm.NewProvider(prof, apiKey, r.httpClient)
	if err != nil {
		return err
	}
	if id == "" {
		r.Engine.SetProvider(name, prof.Model, prov)
	} else {
		r.Engine.SetSessionModel(id, engine.ModelChoice{Name: name, Model: prof.Model, Provider: prov})
	}
	_ = r.Auditor.Record(context.Background(), protocol.AuditEvent{
		Category: "auth",
		Action:   "switch_model",
		Outcome:  "ok",
		Actor:    "user",
		Target:   name + "/" + prof.Model,
	})
	return nil
}

// Reload hot-reloads credentials, skills, instructions, commands, plugins, and MCP servers.
func (r *Runtime) Reload(ctx context.Context) error {
	r.reloadMu.Lock()
	defer r.reloadMu.Unlock()
	r.mu.RLock()
	ws := r.Config.Workspace
	skillsDirs := slices.Clone(r.Config.SkillsDirs)
	trusted := r.Trusted
	pluginsEnabled := !r.disableTools && r.Config.Plugins.Enabled
	hasMCP := !r.disableTools && !r.disableMCP && len(r.Config.MCPServers) > 0
	r.mu.RUnlock()

	newCreds, credsErr := config.LoadCredentials()
	if credsErr != nil {
		return fmt.Errorf("reload credentials: %w", credsErr)
	}
	if pluginsEnabled {
		for _, info := range r.Plugins.Reload() {
			if info.Error != "" {
				return fmt.Errorf("reload plugin %s: %s", info.Path, info.Error)
			}
		}
	}
	newSkills := skills.Discover(ws, skillsDirs, trusted)
	newCmds := instructions.LoadCustomCommands(ws, trusted)
	newSubagents := instructions.LoadSubagentProfiles(ws, trusted)

	r.mu.Lock()
	r.Credentials = newCreds
	r.Redactor.AddSecrets(newCreds.AllSecretValues()...)
	r.Skills = newSkills
	r.Commands = newCmds
	r.Subagents = newSubagents
	sysPrompt := r.buildSystemPromptLocked()
	r.mu.Unlock()

	if !r.disableTools {
		next := newSkills.Tools()
		if err := r.Registry.ReplaceExtensions(r.skillTools, next, false); err != nil {
			return err
		}
		r.skillTools = next
	}
	if hasMCP {
		r.MCP.Reload(ctx)
	}
	r.Engine.SetSystemPrompt(sysPrompt)
	return nil
}

// SubagentProfile returns a single subagent profile under a read lock.
func (r *Runtime) SubagentProfile(name string) (instructions.SubagentProfile, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.Subagents[name]
	return p, ok
}

// ListSkills returns the current skill catalog.
func (r *Runtime) ListSkills() []skills.Skill {
	r.mu.RLock()
	m := r.Skills
	r.mu.RUnlock()
	return m.List()
}

// Doctor returns comprehensive diagnostics across providers, sandbox, browser, tools, plugins, and MCP.
func (r *Runtime) Doctor() DoctorReport {
	r.mu.RLock()
	cfg := r.Config
	creds := r.Credentials
	skillsMgr := r.Skills
	trusted := r.Trusted
	r.mu.RUnlock()

	prov, model := r.Engine.ActiveModel()
	active, deferred := r.Registry.ListNames()
	bPath, bOK := browser.Available(cfg.Web.BrowserBinary)
	return DoctorReport{
		Workspace:        cfg.Workspace,
		TrustedWorkspace: trusted,
		Provider:         prov,
		Model:            model,
		APIKeyConfigured: cfg.ResolveAPIKey(creds, prov) != "",
		ApprovalMode:     r.Policy.Mode(),
		Sandbox:          r.Sandbox.Detect(),
		BrowserAvailable: bOK,
		BrowserPath:      bPath,
		ActiveTools:      len(active),
		FilesEnabled:     r.filesEnabled,
		DeferredTools:    len(deferred),
		SkillsCount:      len(skillsMgr.List()),
		Plugins:          r.Plugins.List(),
		MCPServers:       r.MCP.Status(),
	}
}

// Close cleanly shuts down MCP connections, background shells, plugins, and SQLite store.
func (r *Runtime) Close() error {
	if r.MCP != nil {
		r.MCP.Close()
	}
	if r.Shells != nil {
		r.Shells.CloseAll()
	}
	if r.Plugins != nil {
		r.Plugins.UnloadAll()
	}
	if r.Store != nil {
		return r.Store.Close()
	}
	return nil
}
