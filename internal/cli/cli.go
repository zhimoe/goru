package cli

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"text/tabwriter"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/term"
	"google.golang.org/genai"

	"github.com/zhimoe/aglet/internal/agent"
	"github.com/zhimoe/aglet/internal/commands"
	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/headless"
	"github.com/zhimoe/aglet/internal/permissions"
	"github.com/zhimoe/aglet/internal/subagents"
	"github.com/zhimoe/aglet/internal/tools"
	"github.com/zhimoe/aglet/internal/tui"
	"github.com/zhimoe/aglet/internal/version"
)

func Run(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	switch args[0] {
	case "run", "exec":
		return runCmd(args[1:])
	case "tui":
		return tuiCmd(args[1:])
	case "resume":
		return resumeCmd(args[1:])
	case "sessions":
		return sessionsCmd(args[1:])
	case "review":
		return reviewCmd(args[1:])
	case "config":
		return configCmd(args[1:])
	case "commands":
		return commandsCmd(args[1:])
	case "agents":
		return agentsCmd(args[1:])
	case "mcp":
		return mcpCmd(args[1:])
	case "version", "--version", "-v":
		fmt.Println(version.Version)
		return 0
	case "help", "--help", "-h":
		usage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", args[0])
		usage()
		return 2
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `aglet — a small ADK v2 + Bubble Tea CLI agent

Usage:
  aglet run|exec [flags] [prompt]  one-shot / headless turn ("-" or pipe for stdin)
  aglet tui [flags]                interactive TUI
  aglet resume [ID | --last]       open the TUI for a previous session
  aglet sessions list|export|fork|rename|delete
                                   manage stored sessions without a model key
  aglet review [--base REF]        review a git diff
  aglet config init [--path P]     write an example config
  aglet config show                print resolved config (secrets redacted)
  aglet commands list              list custom slash commands
  aglet agents list                list subagent definitions
  aglet mcp list|resources|read|prompts|prompt
                                   inspect configured MCP servers
  aglet version

Common flags:
  --config PATH      config file (default: ./aglet.json or ~/.config/aglet/config.json)
  --profile NAME     profile from config (default: config.default_profile)
  --model NAME       override the profile model
  --workspace PATH   override workspace
  --session ID       resume/create a session
  --continue         continue the most recent session
  --mode NAME        ask | read-only | auto-edit | full-auto
  --show-thoughts    display thought events when the provider emits them
  --log-file PATH    append diagnostic logs to a file
  --debug            enable debug logging

Aliases: --read-only, --auto-edit, --full-auto, --plan

Run flags:
  --json             emit JSONL events instead of text
  --yes              auto-approve tools that require approval
  --deny             deny all tools that require approval
  --image PATH       attach an image to the prompt (repeatable)
  --stats            report total tokens and elapsed time
`)
}

type commonFlags struct {
	configPath string
	profile    string
	model      string
	workspace  string
	session    string
	cont       bool
	maxCalls   int
	logFile    string
	debug      bool
}

func (c *commonFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&c.configPath, "config", "", "config file path")
	fs.StringVar(&c.profile, "profile", "", "model profile")
	fs.StringVar(&c.model, "model", "", "model override")
	fs.StringVar(&c.workspace, "workspace", "", "workspace directory")
	fs.StringVar(&c.session, "session", "", "session id")
	fs.BoolVar(&c.cont, "continue", false, "continue the most recent session")
	fs.StringVar(&c.logFile, "log-file", "", "append diagnostic logs to this file")
	fs.BoolVar(&c.debug, "debug", false, "enable debug logging")
	fs.IntVar(&c.maxCalls, "max-llm-calls", 0, "max LLM calls (0 = config default)")
}

type modeFlags struct {
	mode     string
	readOnly bool
	autoEdit bool
	fullAuto bool
}

func (m *modeFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&m.mode, "mode", "", "approval mode: ask, read-only, auto-edit, full-auto")
	fs.BoolVar(&m.readOnly, "read-only", false, "alias for --mode read-only")
	fs.BoolVar(&m.readOnly, "plan", false, "alias for --mode read-only")
	fs.BoolVar(&m.autoEdit, "auto-edit", false, "alias for --mode auto-edit")
	fs.BoolVar(&m.fullAuto, "full-auto", false, "alias for --mode full-auto")
	fs.BoolVar(&m.fullAuto, "yolo", false, "alias for --mode full-auto")
}

func (m *modeFlags) resolve(cfg *config.Config) (string, error) {
	mode := ""
	count := 0
	if m.mode != "" {
		mode = config.NormalizeApprovalMode(m.mode)
		count++
	}
	if m.readOnly {
		mode = config.ApprovalReadOnly
		count++
	}
	if m.autoEdit {
		mode = config.ApprovalAutoEdit
		count++
	}
	if m.fullAuto {
		mode = config.ApprovalFullAuto
		count++
	}
	if count > 1 {
		return "", fmt.Errorf("approval mode flags are mutually exclusive")
	}
	if mode == "" {
		mode = config.NormalizeApprovalMode(cfg.ApprovalMode)
	}
	switch mode {
	case config.ApprovalAsk, config.ApprovalReadOnly, config.ApprovalAutoEdit, config.ApprovalFullAuto:
		return mode, nil
	default:
		return "", fmt.Errorf("invalid approval mode %q", mode)
	}
}

func (c *commonFlags) apply(cfg *config.Config) {
	if c.workspace != "" {
		cfg.Workspace = c.workspace
	}
	if c.maxCalls != 0 {
		cfg.Agent.MaxLLMCalls = c.maxCalls
	}
}

func loadConfig(c *commonFlags) (*config.Config, error) {
	cfg, _, err := config.Load(c.configPath)
	if err != nil {
		return nil, err
	}
	c.apply(cfg)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c commonFlags) logger(fallback io.Writer) (*slog.Logger, func(), error) {
	writer := fallback
	closeLog := func() {}
	if c.logFile != "" {
		file, err := os.OpenFile(config.ExpandPath(c.logFile), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			return nil, nil, err
		}
		writer = file
		closeLog = func() { _ = file.Close() }
	}
	level := slog.LevelInfo
	if c.debug {
		level = slog.LevelDebug
	}
	handler := slog.NewTextHandler(writer, &slog.HandlerOptions{Level: level})
	if c.logFile != "" {
		return slog.New(slog.NewJSONHandler(writer, &slog.HandlerOptions{Level: level})), closeLog, nil
	}
	return slog.New(handler), closeLog, nil
}

const maxPromptBytes = 4 * 1024 * 1024

func readPrompt(in io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(in, maxPromptBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxPromptBytes {
		return "", fmt.Errorf("prompt exceeds %d bytes", maxPromptBytes)
	}
	return strings.TrimSpace(string(data)), nil
}

func closeRuntime(rt *agent.Runtime, exitCode *int) {
	if err := rt.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "close runtime: %v\n", err)
		if *exitCode == 0 {
			*exitCode = 1
		}
	}
}

func runCmd(args []string) (exitCode int) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var cf commonFlags
	cf.register(fs)
	var mf modeFlags
	mf.register(fs)
	var jsonOut, yes, deny, showThoughts, stats bool
	var imagePaths []string
	fs.Func("image", "attach a local image (repeatable)", func(path string) error {
		imagePaths = append(imagePaths, path)
		return nil
	})
	fs.BoolVar(&stats, "stats", false, "report elapsed time and aggregate token usage")
	fs.BoolVar(&jsonOut, "json", false, "emit JSONL events")
	fs.BoolVar(&yes, "yes", false, "auto-approve tools")
	fs.BoolVar(&deny, "deny", false, "deny tools requiring approval")
	fs.BoolVar(&showThoughts, "show-thoughts", false, "show thought events")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if yes && deny {
		fmt.Fprintln(os.Stderr, "--yes and --deny are mutually exclusive")
		return 2
	}
	if cf.session != "" && cf.cont {
		fmt.Fprintln(os.Stderr, "--session and --continue are mutually exclusive")
		return 2
	}
	cfg, err := loadConfig(&cf)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 2
	}
	mode, err := mf.resolve(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mode: %v\n", err)
		return 2
	}
	if !flagWasSet(fs, "show-thoughts") {
		showThoughts = cfg.UI.ShowThoughtsEnabled()
	}
	tty := term.IsTerminal(int(os.Stdin.Fd()))
	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if prompt == "-" || prompt == "" && (!tty || len(imagePaths) == 0) {
		if prompt == "-" && tty {
			fmt.Fprintln(os.Stderr, "prompt '-' requires piped stdin")
			return 2
		}
		if prompt == "" && tty {
			fmt.Fprintln(os.Stderr, "prompt required (or pipe text into stdin)")
			return 2
		}
		var err error
		prompt, err = readPrompt(os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read stdin: %v\n", err)
			return 2
		}
	}
	if prompt == "" && len(imagePaths) == 0 {
		fmt.Fprintln(os.Stderr, "empty prompt")
		return 2
	}

	if len(imagePaths) > agent.MaxImagesPerTurn {
		fmt.Fprintf(os.Stderr, "attach no more than %d images per turn\n", agent.MaxImagesPerTurn)
		return 2
	}
	images := make([]*genai.Part, 0, len(imagePaths))
	for _, path := range imagePaths {
		image, err := agent.LoadImage(config.ExpandPath(path))
		if err != nil {
			fmt.Fprintf(os.Stderr, "image: %v\n", err)
			return 2
		}
		images = append(images, image)
	}

	opts := headless.Options{
		Out: os.Stdout, Err: os.Stderr, In: os.Stdin,
		JSON: jsonOut, ShowThoughts: showThoughts, TTY: tty, Yes: yes, Deny: deny, Stats: stats, Images: images,
	}
	approver := headless.NewApprover(opts)
	policy := permissions.NewPolicy(cfg.Permissions, mode)
	logger, closeLog, err := cf.logger(os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "log: %v\n", err)
		return 1
	}
	defer closeLog()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	rt, err := agent.New(ctx, cfg, agent.Options{
		Profile: cf.profile, Model: cf.model, Workspace: cfg.Workspace,
		SessionID: cf.session, Continue: cf.cont,
		Policy: policy, Approver: approver, Logger: logger,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "start: %v\n", err)
		return 1
	}
	defer closeRuntime(rt, &exitCode)

	if name, args, ok := commands.ParseInvocation(prompt); ok {
		if cmd, found := commands.Find(rt.Commands(), name); found {
			prompt = commands.Expand(cmd, args)
		}
	}
	if err := headless.Run(ctx, rt, prompt, opts); err != nil {
		if ctx.Err() != nil {
			return 130
		}
		fmt.Fprintf(os.Stderr, "run: %v\n", err)
		return 1
	}
	return 0
}

func tuiCmd(args []string) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var cf commonFlags
	cf.register(fs)
	var mf modeFlags
	mf.register(fs)
	var showThoughts bool
	fs.BoolVar(&showThoughts, "show-thoughts", false, "show thought events")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if cf.session != "" && cf.cont {
		fmt.Fprintln(os.Stderr, "--session and --continue are mutually exclusive")
		return 2
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "tui requires a TTY; use `aglet run` instead")
		return 2
	}
	cfg, err := loadConfig(&cf)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 2
	}
	mode, err := mf.resolve(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mode: %v\n", err)
		return 2
	}
	if !flagWasSet(fs, "show-thoughts") {
		showThoughts = cfg.UI.ShowThoughtsEnabled()
	}
	return startTUI(cfg, cf, mode, showThoughts)
}

func startTUI(cfg *config.Config, cf commonFlags, mode string, showThoughts bool) (exitCode int) {
	logger, closeLog, err := cf.logger(io.Discard)
	if err != nil {
		fmt.Fprintf(os.Stderr, "log: %v\n", err)
		return 1
	}
	defer closeLog()
	// ADK and provider libraries also use the process-wide loggers.
	previousLogger, previousWriter, previousFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(logger)
	defer func() {
		slog.SetDefault(previousLogger)
		log.SetOutput(previousWriter)
		log.SetFlags(previousFlags)
	}()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	policy := permissions.NewPolicy(cfg.Permissions, mode)
	holder := &tui.ProgramHolder{}
	approver := tui.NewApprover(holder)
	rt, err := agent.New(ctx, cfg, agent.Options{
		Profile: cf.profile, Model: cf.model, Workspace: cfg.Workspace,
		SessionID: cf.session, Continue: cf.cont,
		Policy: policy, Approver: approver, Logger: logger, ShowLogWarnings: true,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "start: %v\n", err)
		return 1
	}
	defer func() {
		cancel()
		closeRuntime(rt, &exitCode)
	}()

	history, err := rt.History(ctx)
	if err != nil {
		logger.Warn("load history", "error", err)
	}
	history = append(history, rt.StartupNotices()...)
	workspace := config.ExpandPath(cfg.Workspace)
	if abs, err := filepath.Abs(workspace); err == nil {
		workspace = abs
	}
	m := tui.NewModel(tui.Config{
		Runtime: rt, Context: ctx, MCPConfig: func() (map[string]config.MCPServerConfig, error) {
			reloaded, err := loadConfig(&cf)
			if err != nil {
				return nil, err
			}
			return reloaded.MCPServers, nil
		}, Profile: rt.ProfileName(), ModelName: rt.ModelName(),
		SessionID: rt.SessionID(), Workspace: workspace, ShowThoughts: showThoughts,
		ApprovalMode: mode, History: history,
	})
	p := tea.NewProgram(m, tea.WithContext(ctx))
	holder.Program = p
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "tui: %v\n", err)
		return 1
	}
	return 0
}

func resumeCmd(args []string) int {
	fs := flag.NewFlagSet("resume", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var cf commonFlags
	cf.register(fs)
	var mf modeFlags
	mf.register(fs)
	var showThoughts, last bool
	fs.BoolVar(&showThoughts, "show-thoughts", false, "show thought events")
	fs.BoolVar(&last, "last", false, "resume the most recent session")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "resume requires a TTY; use `aglet run --session ID` instead")
		return 2
	}
	id := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if last && id != "" {
		fmt.Fprintln(os.Stderr, "--last and an explicit session ID are mutually exclusive")
		return 2
	}
	if id != "" {
		cf.session = id
	} else {
		cf.cont = true
	}
	cfg, err := loadConfig(&cf)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 2
	}
	mode, err := mf.resolve(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mode: %v\n", err)
		return 2
	}
	if !flagWasSet(fs, "show-thoughts") {
		showThoughts = cfg.UI.ShowThoughtsEnabled()
	}
	return startTUI(cfg, cf, mode, showThoughts)
}

func reviewCmd(args []string) (exitCode int) {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var cf commonFlags
	cf.register(fs)
	var base string
	var jsonOut bool
	fs.StringVar(&base, "base", "", "diff against a git revision instead of the working tree")
	fs.BoolVar(&jsonOut, "json", false, "emit JSONL events")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	cfg, err := loadConfig(&cf)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 2
	}
	workspace := config.ExpandPath(cfg.Workspace)
	if abs, err := filepath.Abs(workspace); err == nil {
		workspace = abs
	}
	logger, closeLog, err := cf.logger(os.Stderr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "log: %v\n", err)
		return 1
	}
	defer closeLog()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	var result tools.GitResult
	if base == "" {
		result, err = tools.GitWorkingTreeDiff(ctx, workspace)
	} else {
		result, err = tools.GitDiff(ctx, workspace, base, "", false)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "review: %v\n", err)
		return 1
	}
	if strings.TrimSpace(result.Output) == "" {
		const message = "no changes to review"
		if jsonOut {
			err = jsonv2.MarshalWrite(os.Stdout, struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}{Type: "notice", Text: message})
			if err == nil {
				_, err = fmt.Fprintln(os.Stdout)
			}
		} else {
			_, err = fmt.Fprintln(os.Stdout, message)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "review: %v\n", err)
			return 1
		}
		return 0
	}
	prompt := "Review the following git diff for correctness, risks, regressions, and missing tests. Be concise and cite file paths.\n\n```diff\n" + result.Output + "\n```\n"
	opts := headless.Options{Out: os.Stdout, Err: os.Stderr, In: os.Stdin, JSON: jsonOut, TTY: term.IsTerminal(int(os.Stdin.Fd()))}
	approver := headless.NewApprover(opts)
	policy := permissions.NewPolicy(cfg.Permissions, config.ApprovalReadOnly)
	rt, err := agent.New(ctx, cfg, agent.Options{
		Profile: cf.profile, Model: cf.model, Workspace: workspace,
		SessionID: cf.session, Continue: cf.cont,
		Policy: policy, Approver: approver, Logger: logger,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "start: %v\n", err)
		return 1
	}
	defer closeRuntime(rt, &exitCode)
	if err := headless.Run(ctx, rt, prompt, opts); err != nil {
		if ctx.Err() != nil {
			return 130
		}
		fmt.Fprintf(os.Stderr, "review: %v\n", err)
		return 1
	}
	return 0
}

func writeInitialConfig(path string, content io.Reader, force bool) (err error) {
	var file *os.File
	if force {
		file, err = os.CreateTemp(filepath.Dir(path), ".aglet-config-*")
	} else {
		file, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	}
	if err != nil {
		return err
	}
	if force {
		defer func() {
			if cleanupErr := os.Remove(file.Name()); cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("remove temporary config: %w", cleanupErr))
			}
		}()
	}
	_, writeErr := io.Copy(file, content)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	if force {
		return os.Rename(file.Name(), path)
	}
	return nil
}

func configCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: aglet config init|show")
		return 2
	}
	switch args[0] {
	case "init":
		fs := flag.NewFlagSet("config init", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		path := ""
		force := false
		fs.StringVar(&path, "path", "", "config path")
		fs.BoolVar(&force, "force", false, "overwrite existing file")
		if err := fs.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if path == "" {
			path = config.DefaultPath()
		}
		path = config.ExpandPath(path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "create config dir: %v\n", err)
			return 1
		}
		err := writeInitialConfig(path, strings.NewReader(config.ExampleJSON), force)
		if !force && errors.Is(err, os.ErrExist) {
			fmt.Fprintf(os.Stderr, "refusing to overwrite %s (use --force)\n", path)
			return 2
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "write config: %v\n", err)
			return 1
		}
		fmt.Println(path)
		return 0
	case "show":
		fs := flag.NewFlagSet("config show", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		var cf commonFlags
		cf.register(fs)
		if err := fs.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		cfg, err := loadConfig(&cf)
		if err != nil {
			fmt.Fprintf(os.Stderr, "config: %v\n", err)
			return 2
		}
		b, err := cfg.RedactedJSON()
		if err != nil {
			fmt.Fprintf(os.Stderr, "marshal config: %v\n", err)
			return 1
		}
		fmt.Println(string(b))
		return 0
	default:
		fmt.Fprintln(os.Stderr, "usage: aglet config init|show")
		return 2
	}
}

func commandsCmd(args []string) int {
	if len(args) == 0 || args[0] != "list" {
		fmt.Fprintln(os.Stderr, "usage: aglet commands list")
		return 2
	}
	fs := flag.NewFlagSet("commands list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var cf commonFlags
	cf.register(fs)
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	cfg, err := loadConfig(&cf)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 2
	}
	list, warnings, err := commands.Discover(workspacePath(cfg.Workspace), cfg.Context.CommandsDirs, cfg.Context.MaxSkillBytes)
	if err != nil {
		fmt.Fprintf(os.Stderr, "commands: %v\n", err)
		return 1
	}
	for _, warning := range warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", warning)
	}
	if len(list) == 0 {
		fmt.Println("no custom commands")
		return 0
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "COMMAND\tARGUMENTS\tDESCRIPTION\tPATH")
	for _, cmd := range list {
		fmt.Fprintf(tw, "/%s\t%s\t%s\t%s\n", cmd.Name, cmd.ArgumentHint, cmd.Description, cmd.Path)
	}
	_ = tw.Flush()
	return 0
}

func agentsCmd(args []string) int {
	if len(args) == 0 || args[0] != "list" {
		fmt.Fprintln(os.Stderr, "usage: aglet agents list")
		return 2
	}
	fs := flag.NewFlagSet("agents list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var cf commonFlags
	cf.register(fs)
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	cfg, err := loadConfig(&cf)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 2
	}
	list, warnings, err := subagents.Discover(workspacePath(cfg.Workspace), cfg.Context.AgentsDirs, cfg.Context.MaxSkillBytes)
	if err != nil {
		fmt.Fprintf(os.Stderr, "agents: %v\n", err)
		return 1
	}
	for _, warning := range warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", warning)
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tKIND\tTOOLS\tDESCRIPTION\tPATH")
	for _, def := range list {
		kind := "custom"
		path := def.Path
		if def.BuiltIn {
			kind = "builtin"
			path = "-"
		}
		tools := strings.Join(def.Tools, ",")
		if tools == "" {
			tools = "all"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", def.Name, kind, tools, def.Description, path)
	}
	_ = tw.Flush()
	return 0
}

func workspacePath(p string) string {
	p = config.ExpandPath(p)
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func flagWasSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}
