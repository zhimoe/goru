package security

import (
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/zhimoe/mote/internal/config"
	"github.com/zhimoe/mote/internal/protocol"
)

// Decision is the result of evaluating PolicyEngine on a tool call.
type Decision string

const (
	DecisionAllow Decision = "allow"
	DecisionAsk   Decision = "ask"
	DecisionDeny  Decision = "deny"
)

var dangerousShellSubstrings = []string{
	"rm -rf /",
	"rm -fr /",
	"mkfs.",
	"dd if=",
	":(){:|:&};:",
	"chmod -r 777 /",
	"shutdown ",
	"reboot",
	"rd /s /q",
	"rmdir /s /q",
	"del /f /s /q",
	"diskpart",
	"remove-item -recurse -force",
}

// PolicyEngine evaluates tool calls against permission modes, rules, protected paths, and session grants.
type PolicyEngine struct {
	mu            sync.RWMutex
	modes         map[string]string
	mode          string
	workspace     string
	allowRules    []string
	askRules      []string
	denyRules     []string
	protected     []string
	sessionGrants map[string]map[string]bool
}

func NewPolicyEngine(workspace string, cfg config.PermissionsConfig) *PolicyEngine {
	absWS := ""
	if workspace != "" {
		absWS, _ = filepath.Abs(workspace)
		absWS = resolveCanonicalPath("", absWS)
	}
	mode, err := config.ParsePermissionMode(cfg.Mode)
	if err != nil {
		mode = "ask"
	}
	protected := make([]string, 0, len(cfg.ProtectedPaths))
	for _, p := range cfg.ProtectedPaths {
		protected = append(protected, policyPath(config.ExpandHome(p)))
	}
	return &PolicyEngine{
		modes: map[string]string{}, mode: mode,
		workspace:     absWS,
		allowRules:    slices.Clone(cfg.Allow),
		askRules:      slices.Clone(cfg.Ask),
		denyRules:     slices.Clone(cfg.Deny),
		protected:     protected,
		sessionGrants: make(map[string]map[string]bool),
	}
}

func (p *PolicyEngine) Mode() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.mode
}

func (p *PolicyEngine) SetMode(mode string) error {
	normalized, err := config.ParsePermissionMode(mode)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mode = normalized
	return nil
}

func (p *PolicyEngine) GrantSession(sessionID, toolName string, args map[string]any) {
	sessionID = strings.TrimSpace(sessionID)
	toolName = strings.TrimSpace(toolName)
	if sessionID == "" || toolName == "" || grantKey(toolName, args) == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessionGrants[sessionID] == nil {
		p.sessionGrants[sessionID] = make(map[string]bool)
	}
	p.sessionGrants[sessionID][grantKey(toolName, args)] = true
}

// HasSessionGrant reports whether the exact tool call was persistently approved in this session.
func (p *PolicyEngine) HasSessionGrant(sessionID, toolName string, args map[string]any) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.hasSessionGrant(sessionID, toolName, args)
}

func (p *PolicyEngine) hasSessionGrant(sessionID, toolName string, args map[string]any) bool {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false
	}
	return p.sessionGrants[sessionID][grantKey(toolName, args)]
}

func grantKey(name string, args map[string]any) string {
	b, err := json.Marshal(args, json.Deterministic(true))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s:%x", name, sha256.Sum256(b))
}

// IsReadOnlyAllowed reports whether a tool with the given risk level is permitted in read-only mode.
func IsReadOnlyAllowed(riskLevel string) bool {
	return riskLevel == protocol.RiskRead
}

// Evaluate determines whether a tool call is allowed, denied, or requires human approval.
func (p *PolicyEngine) Evaluate(sessionID, toolName, riskLevel string, args map[string]any) (Decision, string) {
	return p.EvaluateTool(sessionID, toolName, riskLevel, args, false)
}

// EvaluateTool allows MCP configuration to waive only the mode's default prompt.
func (p *PolicyEngine) EvaluateTool(sessionID, toolName, riskLevel string, args map[string]any, skipDefault bool) (Decision, string) {
	return p.EvaluateMode("", sessionID, toolName, riskLevel, args, skipDefault)
}
func (p *PolicyEngine) SetSessionMode(id, mode string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("session_id required")
	}
	normalized, err := config.ParsePermissionMode(mode)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.modes[id] = normalized
	return nil
}
func (p *PolicyEngine) SessionMode(id string) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if mode := p.modes[id]; mode != "" {
		return mode
	}
	return p.mode
}
func (p *PolicyEngine) EvaluateMode(mode, sessionID, toolName, riskLevel string, args map[string]any, skipDefault bool) (Decision, string) {
	if _, err := protocol.ParseRiskLevel(riskLevel); err != nil {
		return DecisionDeny, "invalid tool risk"
	}
	if mode == "" {
		mode = p.SessionMode(sessionID)
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	// 1. Check protected paths on write/exec tools across all affected path args.
	if riskLevel == protocol.RiskWrite || riskLevel == protocol.RiskExec {
		for _, target := range extractPathArgs(args) {
			if p.isProtectedPath(target) {
				return DecisionDeny, "target path is protected: " + target
			}
		}
	}

	// 2. Check dangerous shell commands.
	if toolName == "run_command" {
		if cmd, _ := args["command"].(string); cmd != "" {
			if bad, matched := isDangerousShellCommand(cmd); matched {
				return DecisionDeny, "command matches dangerous blocklist: " + bad
			}
		}
	}

	if toolName == "write_stdin" {
		text, _ := args["text"].(string)
		if matchesAnyRule(p.denyRules, "run_command", map[string]any{"command": text}) {
			return DecisionDeny, "matched shell deny rule"
		}
		if bad, matched := isDangerousShellCommand(text); matched {
			return DecisionDeny, "input matches dangerous blocklist: " + bad
		}
	}
	// 3. Explicit deny always wins.
	if matchesAnyRule(p.denyRules, toolName, args) {
		return DecisionDeny, "matched deny rule"
	}

	// 4. Hard read-only mode boundary overrides ask/allow rules for mutating/exec tools.
	if config.IsReadOnlyMode(mode) && !IsReadOnlyAllowed(riskLevel) {
		return DecisionDeny, "plan mode blocks mutating/exec tools"
	}

	// Input can itself be a command, even when the process was already approved.
	if toolName == "write_stdin" {
		text, _ := args["text"].(string)
		if matchesAnyRule(p.askRules, "run_command", map[string]any{"command": text}) || needsShellReview(strings.TrimSpace(text)) {
			return DecisionAsk, "interactive command requires review"
		}
	}
	// 5. Explicit ask > allow rules.
	if matchesAnyRule(p.askRules, toolName, args) {
		return DecisionAsk, "matched ask rule"
	}
	if toolName == "run_command" {
		cmd, _ := args["command"].(string)
		if needsShellReview(cmd) && !p.hasSessionGrant(sessionID, toolName, args) {
			return DecisionAsk, "compound command, interpreter or destructive operation"
		}
	}
	if toolName == "browser" && !p.hasSessionGrant(sessionID, toolName, args) {
		switch args["action"] {
		case "eval":
			return DecisionAsk, "JavaScript can access browser data and network"
		case "download":
			return DecisionAsk, "browser downloads write files from untrusted origins"
		}
	}
	if matchesAnyRule(p.allowRules, toolName, args) {
		return DecisionAllow, "matched allow rule"
	}

	// Mode-based evaluation.
	switch mode {
	case "yolo":
		return DecisionAllow, "yolo mode"
	case "plan":
		if IsReadOnlyAllowed(riskLevel) {
			return DecisionAllow, "plan mode allows read tools"
		}
		return DecisionDeny, "plan mode blocks mutating/exec tools"
	case "auto":
		if riskLevel == protocol.RiskRead || riskLevel == protocol.RiskWrite {
			// Still ask if any write target (source or destination) is outside workspace.
			if riskLevel == protocol.RiskWrite {
				for _, target := range extractPathArgs(args) {
					if !p.isInsideWorkspace(target) {
						return DecisionAsk, "write target outside workspace: " + target
					}
				}
			}
			return DecisionAllow, "auto mode"
		}
		if p.hasSessionGrant(sessionID, toolName, args) {
			return DecisionAllow, "session grant"
		}
		if skipDefault {
			return DecisionAllow, "tool confirmation disabled"
		}
		return DecisionAsk, "exec requires approval in auto mode"
	default: // "ask"
		if riskLevel == protocol.RiskRead {
			return DecisionAllow, "read-only tool"
		}
		if p.hasSessionGrant(sessionID, toolName, args) {
			return DecisionAllow, "session grant"
		}
		if skipDefault {
			return DecisionAllow, "tool confirmation disabled"
		}
		return DecisionAsk, "approval required"
	}
}

func resolveCanonicalPath(workspace, target string) string {
	expanded := config.ExpandHome(target)
	abs := expanded
	if !filepath.IsAbs(abs) && workspace != "" {
		abs = filepath.Join(workspace, abs)
	}
	abs = filepath.Clean(abs)

	// Walk up to the deepest existing ancestor so symlinks on parent dirs are resolved
	// even when the target file itself does not yet exist.
	cur := abs
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Clean(filepath.Join(parts...))
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
}

func (p *PolicyEngine) isProtectedPath(target string) bool {
	if target == "" {
		return false
	}
	lexical := config.ExpandHome(target)
	if !filepath.IsAbs(lexical) && p.workspace != "" {
		lexical = filepath.Join(p.workspace, lexical)
	}
	lexical = filepath.Clean(lexical)
	canonical := resolveCanonicalPath(p.workspace, target)

	candidates := []string{lexical}
	if canonical != lexical {
		candidates = append(candidates, canonical)
	}
	for _, abs := range candidates {
		for _, pat := range p.protected {
			if ok, _ := doublestar.Match(pat, policyPath(abs)); ok {
				return true
			}
			if p.workspace != "" {
				if rel, err := filepath.Rel(p.workspace, abs); err == nil {
					if ok, _ := doublestar.Match(pat, policyPath(rel)); ok {
						return true
					}
				}
			}
		}
	}
	return false
}

// Policy globs use slash separators in config on all platforms.
func policyPath(path string) string {
	path = filepath.ToSlash(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func (p *PolicyEngine) isInsideWorkspace(target string) bool {
	if target == "" || p.workspace == "" {
		return true
	}
	lexical := config.ExpandHome(target)
	if !filepath.IsAbs(lexical) {
		lexical = filepath.Join(p.workspace, lexical)
	}
	lexical = filepath.Clean(lexical)
	canonical := resolveCanonicalPath(p.workspace, target)

	for _, abs := range []string{lexical, canonical} {
		rel, err := filepath.Rel(p.workspace, abs)
		if err != nil {
			return false
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return false
		}
	}
	return true
}

func extractPathArgs(args map[string]any) []string {
	var paths []string
	if patch, ok := args["patch"].(string); ok {
		for line := range strings.SplitSeq(patch, "\n") {
			if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") {
				name, _, _ := strings.Cut(line[4:], "\t")
				if name != "/dev/null" {
					paths = append(paths, name, strings.TrimPrefix(name, "a/"), strings.TrimPrefix(name, "b/"))
				}
			}
		}
	}
	if names, ok := args["paths"].([]string); ok {
		paths = append(paths, names...)
	}
	if list, ok := args["paths"].([]any); ok {
		for _, v := range list {
			if path, ok := v.(string); ok {
				paths = append(paths, path)
			}
		}
	}
	if args["action"] == "screenshot" {
		if path, ok := args["value"].(string); ok {
			paths = append(paths, path)
		}
	}
	for _, k := range []string{"path", "file_path", "source", "src", "destination", "dst", "target"} {
		if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
			if !slices.Contains(paths, v) {
				paths = append(paths, v)
			}
		}
	}
	return paths
}

func matchesAnyRule(rules []string, toolName string, args map[string]any) bool {
	for _, r := range rules {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if r == toolName || r == "*" {
			return true
		}
		// Pattern syntax: toolName(pattern)
		if open := strings.IndexByte(r, '('); open > 0 && strings.HasSuffix(r, ")") {
			rTool := r[:open]
			pat := r[open+1 : len(r)-1]
			if rTool != toolName {
				continue
			}
			if toolName == "run_command" {
				cmd, _ := args["command"].(string)
				if matchCompoundShell(cmd, pat) {
					return true
				}
			} else if targets := extractPathArgs(args); len(targets) > 0 {
				normPat := policyPath(pat)
				for _, target := range targets {
					if ok, _ := doublestar.Match(normPat, policyPath(target)); ok {
						return true
					}
				}
			} else if urlStr, _ := args["url"].(string); urlStr != "" {
				if strings.Contains(urlStr, pat) {
					return true
				}
			}
		}
	}
	return false
}

// matchCompoundShell requires EVERY subcommand separated by &&, ||, ;, or | to match prefix pat.
func matchCompoundShell(cmd, pat string) bool {
	parts := splitShellSegments(cmd)
	if len(parts) == 0 {
		return false
	}
	want := strings.TrimSpace(pat)
	if runtime.GOOS == "windows" {
		want = normalizeWindowsCmdPrefix(want)
	}
	for _, seg := range parts {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if runtime.GOOS == "windows" {
			seg = normalizeWindowsCmdPrefix(seg)
		}
		if seg != want && !strings.HasPrefix(seg, want+" ") {
			return false
		}
	}
	return true
}

func normalizeWindowsCmdPrefix(seg string) string {
	seg = strings.ToLower(strings.TrimSpace(seg))
	head, rest, found := strings.Cut(seg, " ")
	head = strings.TrimSuffix(head, ".exe")
	if !found {
		return head
	}
	return head + " " + strings.TrimSpace(rest)
}

func splitShellSegments(cmd string) []string {
	replacer := strings.NewReplacer("&&", "\n", "||", "\n", ";", "\n", "|", "\n")
	raw := replacer.Replace(cmd)
	var out []string
	for line := range strings.SplitSeq(raw, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func isDangerousShellCommand(cmd string) (string, bool) {
	lower := strings.ToLower(cmd)
	for _, bad := range dangerousShellSubstrings {
		if strings.Contains(lower, bad) {
			return bad, true
		}
	}
	for _, seg := range splitShellSegments(lower) {
		fields := strings.Fields(seg)
		if len(fields) >= 2 && (fields[0] == "format" || strings.HasSuffix(fields[0], "\\format.com")) {
			return "format", true
		}
		if len(fields) >= 3 && (fields[0] == "rm" || strings.HasSuffix(fields[0], "/rm")) {
			var recursive, force, rootTarget bool
			for _, f := range fields[1:] {
				switch {
				case f == "--recursive":
					recursive = true
				case f == "--force":
					force = true
				case strings.HasPrefix(f, "-") && !strings.HasPrefix(f, "--"):
					if strings.ContainsRune(f, 'r') {
						recursive = true
					}
					if strings.ContainsRune(f, 'f') {
						force = true
					}
				case f == "/" || f == "/*":
					rootTarget = true
				}
			}
			if recursive && force && rootTarget {
				return "rm -rf /", true
			}
		}
	}
	return "", false
}

// Auto-approval accepts simple argv only. Shell expansion and command
// composition require review even if a leading command matches an allow rule.
func needsShellReview(cmd string) bool {
	// Common diagnostic redirections do not change the command being run:
	// stderr-to-stdout and writes to the null device are safe to ignore when
	// classifying the underlying build/test command. Redirects to real files
	// and pipes still require review.
	cleaned := strings.ToLower(cmd)
	for _, redirect := range []string{
		"2>&1", "2> /dev/null", "2>/dev/null", "> /dev/null", ">/dev/null",
		"2> nul", "2>nul", "> nul", ">nul",
	} {
		cleaned = strings.ReplaceAll(cleaned, redirect, "")
	}
	metaChars := "&|;<>()$\x60\\\r\n\"'{}!%^"
	if runtime.GOOS == "windows" {
		// On Windows, backslash is the native path separator, not a POSIX escape char.
		metaChars = "&|;<>()$\x60\r\n\"'{}!%^"
	}
	if strings.ContainsAny(cleaned, metaChars) {
		return true
	}
	words := strings.Fields(cleaned)
	if len(words) == 0 {
		return true
	}
	// Unknown executables and wrappers can delegate to another command.
	// Limit unattended execution to simple, recognized forms.
	name := strings.TrimSuffix(words[0], ".exe")
	switch name {
	case "ls", "pwd", "echo", "printf", "cat", "head", "tail", "wc", "stat", "date", "whoami", "true", "false", "uname", "which", "where", "dir", "type", "grep", "findstr":
		return false
	case "git":
		if len(words) >= 2 && slices.Contains([]string{"--version", "version"}, words[1]) {
			return false
		}
		if len(words) < 2 || !slices.Contains([]string{"status", "diff", "log", "show", "ls-files", "rev-parse"}, words[1]) {
			return true
		}
		for _, arg := range words[2:] {
			if strings.HasPrefix(arg, "--output") || arg == "--ext-diff" || arg == "--textconv" {
				return true
			}
		}
		return false
	case "go":
		// Build/test toolchains are the standard unattended coding loop.
		return len(words) < 2 || !slices.Contains([]string{
			"test", "build", "vet", "fmt", "mod", "list", "env", "version",
		}, words[1])
	case "python", "python3", "py":
		if len(words) >= 2 && slices.Contains([]string{"--version", "-v"}, words[1]) {
			return false
		}
		return len(words) < 3 || words[1] != "-m" || !slices.Contains([]string{
			"unittest", "pytest", "compileall",
		}, words[2])
	case "node":
		if len(words) >= 2 && slices.Contains([]string{"--version", "-v"}, words[1]) {
			return false
		}
		return len(words) < 2 || words[1] != "--test"
	case "cargo":
		if len(words) >= 2 && slices.Contains([]string{"--version", "-v"}, words[1]) {
			return false
		}
		return len(words) < 2 || !slices.Contains([]string{
			"test", "check", "build", "clippy", "fmt",
		}, words[1])
	case "gofmt", "pytest":
		return false
	default:
		return true
	}
}

func (p *PolicyEngine) ForgetSession(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.modes, id)
	delete(p.sessionGrants, id)
}
