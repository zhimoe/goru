package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/plugin"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session/compaction"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/zhimoe/aglet/internal/commands"
	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/hooks"
	"github.com/zhimoe/aglet/internal/instructions"
	mcpmanager "github.com/zhimoe/aglet/internal/mcp"
	"github.com/zhimoe/aglet/internal/permissions"
	"github.com/zhimoe/aglet/internal/plan"
	sessionstore "github.com/zhimoe/aglet/internal/session"
	"github.com/zhimoe/aglet/internal/skills"
	"github.com/zhimoe/aglet/internal/subagents"
	"github.com/zhimoe/aglet/internal/tools"
)

type Options struct {
	Profile         string
	Model           string
	Workspace       string
	SessionID       string
	Continue        bool
	Policy          *permissions.Policy
	Approver        permissions.Approver
	Logger          *slog.Logger
	ShowLogWarnings bool

	// ModelLLM is a test/integration hook. When set, it replaces the
	// openaimodel instance (and skips the API key requirement).
	ModelLLM model.LLM
}

// Runtime owns the ADK agent, runner, tools and session store.
type Runtime struct {
	cfg          *config.Config
	profile      string
	modelName    string
	llm          model.LLM
	testLLM      model.LLM
	userID       string
	appName      string
	runner       *runner.Runner
	systemPrompt string
	rootTools    []tool.Tool
	localTools   []tool.Tool
	compaction   *compaction.Config
	store        *sessionstore.Store
	mcp          *mcpmanager.Manager
	plan         *plan.Board
	jobs         *tools.JobManager
	log          *slog.Logger

	hookRunner     *hooks.Runner
	hookBridge     *hookBridge
	hookPlugin     *plugin.Plugin
	toolHookPlugin *plugin.Plugin
	hub            *emitterHub
	runMu          sync.Mutex

	subagentList []subagents.Definition
	commandList  []commands.Command
	skillList    []skills.Skill
	instr        []instructions.Section
	toolDeps     tools.Deps
	genConfig    *genai.GenerateContentConfig
	subagentSem  chan struct{}

	modelMu sync.Mutex
	models  map[string]model.LLM

	closeOnce sync.Once
	closeErr  error

	mu        sync.RWMutex
	sessionID string
}

func New(ctx context.Context, cfg *config.Config, opts Options) (*Runtime, error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	hub := newEmitterHub()
	if opts.ShowLogWarnings {
		logger = slog.New(noticeLogger{Handler: logger.Handler(), hub: hub})
	}
	profileName, profile, err := cfg.ResolveProfile(opts.Profile, opts.Model)
	if err != nil {
		return nil, err
	}
	var rootLLM model.LLM
	var testLLM model.LLM
	if opts.ModelLLM != nil {
		rootLLM = opts.ModelLLM
		testLLM = opts.ModelLLM
	} else {
		rootLLM, err = buildModel(profile)
		if err != nil {
			return nil, err
		}
	}
	workspace := opts.Workspace
	if workspace == "" {
		workspace = cfg.Workspace
	}
	workspace, err = filepath.Abs(config.ExpandPath(workspace))
	if err != nil {
		return nil, fmt.Errorf("resolve workspace: %w", err)
	}

	instr, warnings, err := instructions.Load(workspace, cfg.Context.InstructionFiles, cfg.Context.MaxInstructionBytes)
	if err != nil {
		return nil, fmt.Errorf("load instructions: %w", err)
	}
	logWarnings(logger, "instructions", warnings)
	var skillList []skills.Skill
	if cfg.Context.SkillsEnabledValue() {
		var warnings []string
		skillList, warnings, err = skills.Discover(workspace, cfg.Context.SkillsDirs, cfg.Context.MaxSkillBytes)
		if err != nil {
			return nil, fmt.Errorf("load skills: %w", err)
		}
		logWarnings(logger, "skill", warnings)
	}
	subagentList, warnings, err := subagents.Discover(workspace, cfg.Context.AgentsDirs, cfg.Context.MaxSkillBytes)
	if err != nil {
		return nil, fmt.Errorf("load subagents: %w", err)
	}
	logWarnings(logger, "subagent", warnings)
	commandList, warnings, err := commands.Discover(workspace, cfg.Context.CommandsDirs, cfg.Context.MaxSkillBytes)
	if err != nil {
		return nil, fmt.Errorf("load commands: %w", err)
	}
	logWarnings(logger, "command", warnings)

	board := plan.New()
	jobs := tools.NewJobManager()
	policy := opts.Policy
	if policy == nil {
		policy = permissions.NewPolicy(cfg.Permissions, cfg.ApprovalMode)
	}
	toolDeps := tools.Deps{
		Workspace:  workspace,
		Policy:     policy,
		Approver:   opts.Approver,
		Plan:       board,
		Skills:     skillList,
		Jobs:       jobs,
		Web:        cfg.Web,
		LSPServers: cfg.LSPServers,
	}

	var store *sessionstore.Store
	var mcpManager *mcpmanager.Manager
	fail := func(err error) (*Runtime, error) {
		if mcpManager != nil {
			_ = mcpManager.Close()
		}
		_ = jobs.Close()
		if store != nil {
			_ = store.Close()
		}
		return nil, err
	}

	store, err = sessionstore.Open(cfg.SessionDB, config.AppName, "local")
	if err != nil {
		return fail(err)
	}
	desired := opts.SessionID
	if desired == "" && opts.Continue {
		desired, err = store.LatestID(ctx)
		if err != nil {
			return fail(err)
		}
	}
	source := "startup"
	if desired != "" {
		exists, err := store.Exists(ctx, desired)
		if err != nil {
			return fail(err)
		}
		if exists {
			source = "resume"
		}
	}
	sessionID, err := store.Ensure(ctx, desired)
	if err != nil {
		return fail(err)
	}

	rt := &Runtime{
		cfg:          cfg,
		profile:      profileName,
		modelName:    profile.Model,
		llm:          rootLLM,
		testLLM:      testLLM,
		userID:       "local",
		appName:      config.AppName,
		store:        store,
		plan:         board,
		jobs:         jobs,
		log:          logger,
		hub:          hub,
		subagentList: subagentList,
		commandList:  commandList,
		skillList:    skillList,
		instr:        instr,
		toolDeps:     toolDeps,
		subagentSem:  make(chan struct{}, 4),
		models:       map[string]model.LLM{},
		sessionID:    sessionID,
	}
	rt.hookRunner = hooks.New(cfg.Hooks, hooks.Options{
		Workspace:      workspace,
		SessionID:      rt.SessionID,
		PermissionMode: rt.ApprovalMode,
		Logger:         logger,
	})
	rt.hookBridge = newHookBridge(rt.hookRunner, rt.hub)
	start := rt.hookRunner.Run(ctx, config.HookSessionStart, hooks.Input{Source: source})
	for _, msg := range start.SystemMessages {
		rt.hub.Notice(msg)
	}
	for _, msg := range start.Warnings {
		logger.Warn("hook warning", "detail", msg)
	}

	prompt, err := BuildSystemPrompt(cfg, workspace, instr, skillList, subagentList, start.AdditionalContext)
	if err != nil {
		return fail(err)
	}
	comp, err := buildCompaction(cfg.Agent.Compaction)
	if err != nil {
		return fail(err)
	}
	rt.genConfig = &genai.GenerateContentConfig{Temperature: cfg.Agent.Temperature}

	mainPlugin, toolPlugin, err := rt.hookBridge.plugins()
	if err != nil {
		return fail(err)
	}
	rt.hookPlugin = mainPlugin
	rt.toolHookPlugin = toolPlugin

	localTools, err := tools.NewLocalTools(toolDeps)
	if err != nil {
		return fail(err)
	}
	taskTool, err := newTaskTool(rt)
	if err != nil {
		return fail(err)
	}
	rt.localTools = append(localTools, taskTool)
	mcpManager, err = rt.connectMCP(ctx, cfg.MCPServers, cfg.StrictMCP)
	if err != nil {
		return fail(err)
	}
	rt.mcp = mcpManager
	rt.rootTools = append(slices.Clone(rt.localTools), mcpManager.Tools()...)
	rt.systemPrompt = prompt
	rt.compaction = comp
	rt.runner, err = rt.buildRunner(rootLLM)
	if err != nil {
		return fail(err)
	}
	return rt, nil
}

func logWarnings(logger *slog.Logger, kind string, warnings []string) {
	for _, warning := range warnings {
		logger.Warn(kind+" warning", "detail", warning)
	}
}

func pluginList(p *plugin.Plugin) []*plugin.Plugin {
	if p == nil {
		return nil
	}
	return []*plugin.Plugin{p}
}

func buildCompaction(c config.CompactionConfig) (*compaction.Config, error) {
	if c.TokenThreshold == 0 && c.CompactionInterval == 0 {
		return nil, nil
	}
	cc := &compaction.Config{
		TokenThreshold:     c.TokenThreshold,
		EventRetentionSize: c.EventRetentionSize,
		CompactionInterval: c.CompactionInterval,
		OverlapSize:        c.OverlapSize,
	}
	if err := cc.Validate(); err != nil {
		return nil, fmt.Errorf("agent.compaction: %w", err)
	}
	return cc, nil
}

func (r *Runtime) SessionID() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sessionID
}

func (r *Runtime) ModelName() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.modelName
}

func (r *Runtime) ProfileName() string { return r.profile }

func (r *Runtime) StartupNotices() []Event {
	return r.hub.drainNotices()
}

func (r *Runtime) ApprovalMode() string {
	if r.toolDeps.Policy == nil {
		return config.ApprovalAsk
	}
	return r.toolDeps.Policy.Mode()
}

func (r *Runtime) SetApprovalMode(mode string) {
	if r.toolDeps.Policy != nil {
		r.toolDeps.Policy.SetMode(mode)
	}
}

func (r *Runtime) RevokeApprovals(tool string) {
	if r.toolDeps.Policy != nil {
		r.toolDeps.Policy.RevokeSession(tool)
	}
}

func (r *Runtime) MCPTools() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.mcp == nil {
		return nil
	}
	list := r.mcp.Tools()
	out := make([]string, 0, len(list))
	for _, t := range list {
		out = append(out, t.Name())
	}
	return out
}

func (r *Runtime) Skills() []skills.Skill {
	out := make([]skills.Skill, len(r.skillList))
	copy(out, r.skillList)
	return out
}

// Subagents returns the discovered subagent definitions.
func (r *Runtime) Subagents() []subagents.Definition {
	out := make([]subagents.Definition, len(r.subagentList))
	copy(out, r.subagentList)
	return out
}

// Commands returns the discovered custom slash commands.
func (r *Runtime) Commands() []commands.Command {
	out := make([]commands.Command, len(r.commandList))
	copy(out, r.commandList)
	return out
}

// SetSession switches the active session. Call only while idle.
func (r *Runtime) SetSession(ctx context.Context, id string) (string, error) {
	r.runMu.Lock()
	defer r.runMu.Unlock()
	ensured, err := r.store.Ensure(ctx, id)
	if err != nil {
		return "", err
	}
	r.activateSession(ensured)
	return ensured, nil
}

func (r *Runtime) ResumeSession(ctx context.Context, id string) ([]Event, error) {
	r.runMu.Lock()
	defer r.runMu.Unlock()
	history, err := r.HistoryFor(ctx, id)
	if err != nil {
		return nil, err
	}
	r.activateSession(id)
	return history, nil
}

func (r *Runtime) activateSession(ensured string) {
	r.mu.Lock()
	if r.sessionID != ensured {
		r.RevokeApprovals("")
	}
	r.sessionID = ensured
	r.mu.Unlock()
}

func (r *Runtime) ListSessions(ctx context.Context) ([]sessionstore.Info, error) {
	return r.store.List(ctx)
}

// Run sends one user turn to the agent and streams normalized events.
func (r *Runtime) Run(ctx context.Context, prompt string, emit Emitter) error {
	return r.RunWithImages(ctx, prompt, nil, emit)
}

// RunWithImages sends a prompt and explicitly attached user images.
func (r *Runtime) RunWithImages(ctx context.Context, prompt string, images []*genai.Part, emit Emitter) error {
	if strings.TrimSpace(prompt) == "" && len(images) == 0 {
		return fmt.Errorf("empty prompt")
	}
	if len(images) > MaxImagesPerTurn {
		return fmt.Errorf("attach no more than %d images per turn", MaxImagesPerTurn)
	}
	if emit == nil {
		emit = func(Event) {}
	}
	r.runMu.Lock()
	defer r.runMu.Unlock()
	if r.runner == nil {
		return fmt.Errorf("runtime is not ready")
	}
	r.hub.SetSink(emit)
	defer r.hub.SetSink(nil)

	sessionID := r.SessionID()
	if err := ctx.Err(); err != nil {
		r.hub.Emit(Event{Type: EventDone})
		return err
	}
	r.plan.SetEmitter(func(steps []plan.Step) {
		r.hub.Emit(Event{Type: EventPlan, Plan: append([]plan.Step(nil), steps...)})
	})
	defer r.plan.SetEmitter(nil)

	parts := make([]*genai.Part, 0, 1+len(images))
	if prompt != "" {
		parts = append(parts, genai.NewPartFromText(prompt))
	}
	parts = append(parts, images...)
	msg := genai.NewContentFromParts(parts, genai.RoleUser)
	mapper := &Mapper{}
	for ev, err := range r.runner.Run(withHookToolState(ctx), r.userID, sessionID, msg, adkagent.RunConfig{
		StreamingMode: adkagent.StreamingModeSSE,
		MaxLLMCalls:   r.cfg.Agent.LLMCallLimit(),
	}) {
		if err != nil {
			if ctx.Err() != nil {
				r.hub.Emit(Event{Type: EventDone})
				return ctx.Err()
			}
			r.hub.Emit(Event{Type: EventError, Err: err})
			r.hub.Emit(Event{Type: EventDone})
			return err
		}
		for _, e := range mapper.Map(ev) {
			r.hub.Emit(e)
			if e.Type == EventError && ev.IsFinalResponse() {
				r.hub.Emit(Event{Type: EventDone})
				return e.Err
			}
		}
	}
	r.hub.Emit(Event{Type: EventDone})
	return ctx.Err()
}

// History replays the stored session events for UI display.
func (r *Runtime) History(ctx context.Context) ([]Event, error) {
	return r.HistoryFor(ctx, r.SessionID())
}

func (r *Runtime) HistoryFor(ctx context.Context, sessionID string) ([]Event, error) {
	sess, err := r.store.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var out []Event
	var steps []plan.Step
	for ev := range sess.Events().All() {
		for _, mapped := range MapHistory(ev) {
			out = append(out, mapped)
			if result := mapped.Result; result != nil && result.Name == "update_plan" && !result.IsError {
				restored, err := decodeSavedPlan(result.Result["plan"])
				if err != nil {
					out = append(out, Event{Type: EventNotice, Text: fmt.Sprintf("could not restore plan from event %s: %v", ev.ID, err)})
				} else {
					steps = restored
				}
			}
		}
	}
	if len(steps) > 0 {
		out = append(out, Event{Type: EventPlan, Plan: steps})
	}
	return out, nil
}

func decodeSavedPlan(value any) ([]plan.Step, error) {
	items, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("expected an array of plan steps")
	}
	steps := make([]plan.Step, 0, len(items))
	for i, item := range items {
		fields, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("plan step %d must be an object", i+1)
		}
		text, ok := fields["step"].(string)
		if !ok {
			return nil, fmt.Errorf("plan step %d must have a text field named step", i+1)
		}
		var status string
		if raw := fields["status"]; raw != nil {
			status, ok = raw.(string)
			if !ok {
				return nil, fmt.Errorf("plan step %d status must be a string", i+1)
			}
		}
		steps = append(steps, plan.Step{Step: text, Status: status})
	}
	return plan.Normalize(steps)
}

// RunShellWithHooks runs a shell escape and fires PreToolUse/PostToolUse hooks
// exactly once around the command.
func (r *Runtime) RunShellWithHooks(ctx context.Context, command string) (tools.ShellResult, error) {
	r.runMu.Lock()
	defer r.runMu.Unlock()
	var notices []string
	addNotices := func(res hooks.Result) {
		notices = append(notices, res.SystemMessages...)
		notices = append(notices, res.Warnings...)
	}
	if r.hookRunner != nil {
		res := r.hookRunner.Run(ctx, config.HookPreToolUse, hooks.Input{
			ToolName:  "run_command",
			ToolInput: map[string]any{"command": command},
			ToolUseID: "shell-escape",
		})
		addNotices(res)
		if res.Blocked {
			return tools.ShellResult{
				Command: command, Stdout: strings.Join(notices, "\n"),
				ExitCode: -1, Status: tools.JobKilled,
			}, fmt.Errorf("blocked by PreToolUse hook: %s", res.Reason)
		}
	}
	result, err := tools.RunShell(ctx, r.toolDeps, tools.ShellRequest{Command: command})
	if r.hookRunner != nil && result.Command != "" {
		toolErr := ""
		if err != nil {
			toolErr = err.Error()
		}
		res := r.hookRunner.Run(ctx, config.HookPostToolUse, hooks.Input{
			ToolName:  "run_command",
			ToolInput: map[string]any{"command": command},
			ToolUseID: "shell-escape",
			ToolResponse: map[string]any{
				"exit_code": result.ExitCode,
				"output":    result.Stdout,
			},
			ToolError: toolErr,
		})
		addNotices(res)
		if res.Blocked {
			notices = append(notices, "PostToolUse hook: "+res.Reason)
		}
	}
	if len(notices) > 0 {
		if result.Stdout != "" && !strings.HasSuffix(result.Stdout, "\n") {
			result.Stdout += "\n"
		}
		result.Stdout += "[hook] " + strings.Join(notices, "\n[hook] ")
	}
	return result, err
}

func (r *Runtime) Close() error {
	if r == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		r.runMu.Lock()
		defer r.runMu.Unlock()
		if r.hookRunner != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			res := r.hookRunner.Run(ctx, config.HookSessionEnd, hooks.Input{})
			cancel()
			for _, msg := range res.SystemMessages {
				r.log.Info("hook", "detail", msg)
			}
			for _, msg := range res.Warnings {
				r.log.Warn("hook warning", "detail", msg)
			}
		}
		var errs []error
		if r.jobs != nil {
			errs = append(errs, r.jobs.Close())
		}
		if r.mcp != nil {
			errs = append(errs, r.mcp.Close())
		}
		if r.store != nil {
			errs = append(errs, r.store.Close())
		}
		r.closeErr = errors.Join(errs...)
	})
	return r.closeErr
}
