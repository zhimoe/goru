package permissions

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"sync"

	"github.com/zhimoe/aglet/internal/config"
)

// Decision is the user's answer to an approval request.
type Decision int

const (
	DecisionDeny Decision = iota
	DecisionAllowOnce
	DecisionAllowSession
)

// ApprovalRequest describes a tool call that needs human approval.
type ApprovalRequest struct {
	ToolName     string
	Server       string // MCP server name; empty for local tools
	Agent        string // agent or subagent requesting the call; empty when unknown
	Summary      string
	Args         map[string]any
	Diff         string
	Path         string // Canonical workspace-relative target for direct file tools.
	Destination  string // Second canonical path for a move.
	DefaultAllow bool   // Tool-specific default when no explicit rule matches.
}

// Approver asks the frontend (headless stdin or TUI modal) for a decision.
type Approver interface {
	Approve(ctx context.Context, req ApprovalRequest) (Decision, error)
}

type class int

const (
	classAllow class = iota
	classAsk
	classDeny
)

// Policy applies allow/ask/deny rules, an approval mode, and session grants.
type Policy struct {
	auto         []string
	require      []string
	deny         []string
	mode         string
	commandRules []config.CommandRule
	pathRules    []config.PathRule

	mu             sync.Mutex
	sessionAllowed map[grantKey]bool
}

func NewPolicy(cfg config.PermissionsConfig, modes ...string) *Policy {
	mode := config.ApprovalAsk
	if len(modes) > 0 && modes[0] != "" {
		mode = config.NormalizeApprovalMode(modes[0])
	}
	commandRules := make([]config.CommandRule, len(cfg.CommandRules))
	for i, rule := range cfg.CommandRules {
		commandRules[i] = config.CommandRule{Prefix: slices.Clone(rule.Prefix), Action: rule.Action}
	}
	return &Policy{
		auto:           append([]string(nil), cfg.AutoApprove...),
		require:        append([]string(nil), cfg.RequireApproval...),
		deny:           append([]string(nil), cfg.Deny...),
		mode:           mode,
		commandRules:   commandRules,
		pathRules:      slices.Clone(cfg.PathRules),
		sessionAllowed: map[grantKey]bool{},
	}
}

func (p *Policy) Mode() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mode
}

func (p *Policy) SetMode(mode string) {
	mode = config.NormalizeApprovalMode(mode)
	p.mu.Lock()
	p.mode = mode
	p.mu.Unlock()
}

func matchAny(patterns []string, name string) bool {
	for _, p := range patterns {
		ok, err := path.Match(p, name)
		if err == nil && ok {
			return true
		}
		if p == name {
			return true
		}
	}
	return false
}

var readOnlyTools = map[string]bool{
	"read_file":   true,
	"list_dir":    true,
	"glob":        true,
	"grep":        true,
	"git_status":  true,
	"git_diff":    true,
	"git_log":     true,
	"load_skill":  true,
	"update_plan": true,
	"task":        true,
	"web_fetch":   true,
	"web_search":  true,
	"bash_output": true,
	"kill_shell":  true,
}

func externalLookup(name string) bool {
	return name == "web_fetch" || name == "web_search"
}

type modeKey struct{}

// WithReadOnly limits all calls in this context to the read-only tool set.
func WithReadOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, modeKey{}, config.ApprovalReadOnly)
}

func EffectiveMode(ctx context.Context, fallback string) string {
	if mode, ok := ctx.Value(modeKey{}).(string); ok {
		return mode
	}
	return fallback
}

type grantKey struct {
	tool        string
	command     string
	cwd         string
	path        string
	destination string
	lookup      string
}

func sessionGrant(req ApprovalRequest) grantKey {
	key := grantKey{tool: req.ToolName, path: req.Path, destination: req.Destination}
	if req.ToolName == "run_command" {
		key.command, _ = req.Args["command"].(string)
		key.cwd, _ = req.Args["cwd"].(string)
	}
	if req.ToolName == "web_fetch" {
		key.lookup, _ = req.Args["url"].(string)
	}
	if req.ToolName == "web_search" {
		key.lookup, _ = req.Args["query"].(string)
	}
	return key
}

func simpleCommand(command string, words []string) bool {
	if len(words) == 0 || strings.TrimSpace(command) != strings.Join(words, " ") {
		return false
	}
	for _, word := range words {
		for _, r := range word {
			if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || strings.ContainsRune("_./:@=+,-", r)) {
				return false
			}
		}
	}
	return true
}

func (p *Policy) scopedRules(req ApprovalRequest) (deny, require, allow bool) {
	record := func(action string, canAllow bool) {
		switch action {
		case "deny":
			deny = true
		case "require":
			require = true
		case "allow":
			allow = allow || canAllow
		}
	}
	if req.ToolName == "run_command" && len(p.commandRules) > 0 {
		command, _ := req.Args["command"].(string)
		words := strings.Fields(command)
		simple := simpleCommand(command, words)
		for _, rule := range p.commandRules {
			if len(rule.Prefix) > 0 && len(words) >= len(rule.Prefix) && slices.Equal(words[:len(rule.Prefix)], rule.Prefix) {
				record(rule.Action, simple)
			}
		}
	}
	if req.Path != "" {
		pathAllows := false
		destinationAllows := req.Destination == ""
		for _, rule := range p.pathRules {
			if !matchAny([]string{rule.Tool}, req.ToolName) {
				continue
			}
			matchesPath, _ := doublestar.Match(rule.Path, req.Path)
			matchesDestination := false
			if req.Destination != "" {
				matchesDestination, _ = doublestar.Match(rule.Path, req.Destination)
			}
			if matchesPath || matchesDestination {
				record(rule.Action, false)
				if rule.Action == "allow" {
					pathAllows = pathAllows || matchesPath
					destinationAllows = destinationAllows || matchesDestination
				}
			}
		}
		allow = allow || (pathAllows && destinationAllows)
	}
	return deny, require, allow
}

func (p *Policy) decide(req ApprovalRequest, mode string) class {
	deny, require, allow := p.scopedRules(req)
	if deny || matchAny(p.deny, req.ToolName) {
		return classDeny
	}
	if mode == config.ApprovalReadOnly && (req.Server != "" || !readOnlyTools[req.ToolName]) {
		return classDeny
	}
	if mode == config.ApprovalFullAuto {
		return classAllow
	}
	if require || matchAny(p.require, req.ToolName) {
		return classAsk
	}
	if allow || matchAny(p.auto, req.ToolName) || req.DefaultAllow {
		return classAllow
	}
	if !externalLookup(req.ToolName) {
		if mode == config.ApprovalReadOnly || mode == config.ApprovalAutoEdit &&
			(readOnlyTools[req.ToolName] || req.ToolName == "write_file" || req.ToolName == "edit_file") {
			return classAllow
		}
	}
	return classAsk
}

// Authorize enforces the policy. For classAsk it calls approver and records a
// session grant when the user chooses "always".
func (p *Policy) Authorize(ctx context.Context, req ApprovalRequest, approver Approver) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mode := EffectiveMode(ctx, p.Mode())
	switch p.decide(req, mode) {
	case classDeny:
		return fmt.Errorf("tool %q denied by policy (mode %s)", req.ToolName, mode)
	case classAllow:
		return nil
	}

	key := sessionGrant(req)
	p.mu.Lock()
	allowed := p.sessionAllowed[key]
	p.mu.Unlock()
	if allowed {
		return nil
	}
	if approver == nil {
		return fmt.Errorf("tool %q requires approval but no approver is configured", req.ToolName)
	}
	d, err := approver.Approve(ctx, req)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	switch d {
	case DecisionAllowOnce:
		return nil
	case DecisionAllowSession:
		p.mu.Lock()
		p.sessionAllowed[key] = true
		p.mu.Unlock()
		return nil
	default:
		return fmt.Errorf("tool %q rejected by user", req.ToolName)
	}
}

// RevokeSession removes grants for a tool, or every grant if tool is empty.
func (p *Policy) RevokeSession(tool string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if tool == "" {
		clear(p.sessionAllowed)
		return
	}
	for key := range p.sessionAllowed {
		if key.tool == tool {
			delete(p.sessionAllowed, key)
		}
	}
}

// AutoApprover is useful for tests and explicit --yes mode.
type AutoApprover struct{}

func (AutoApprover) Approve(context.Context, ApprovalRequest) (Decision, error) {
	return DecisionAllowOnce, nil
}
