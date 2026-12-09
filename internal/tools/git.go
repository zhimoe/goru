package tools

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"github.com/zhimoe/aglet/internal/textutil"
)

const (
	gitTimeout    = 30 * time.Second
	maxGitBytes   = 64 * 1024
	maxGitLogRows = 50
)

type gitStatusArgs struct{}

type gitDiffArgs struct {
	Staged bool   `json:"staged,omitempty" jsonschema:"Show staged changes instead of unstaged changes."`
	Path   string `json:"path,omitempty" jsonschema:"Optional path or directory to limit the diff."`
	Base   string `json:"base,omitempty" jsonschema:"Optional git revision to diff against, e.g. main."`
}

type gitLogArgs struct {
	Limit int    `json:"limit,omitempty" jsonschema:"Number of commits (default 10, max 50)."`
	Path  string `json:"path,omitempty" jsonschema:"Optional path to limit history."`
}

type gitCommitArgs struct {
	Message string `json:"message" jsonschema:"Commit message."`
	All     bool   `json:"all,omitempty" jsonschema:"Stage all changes with git add -A before committing."`
}

type GitResult struct {
	Output    string `json:"output"`
	Truncated bool   `json:"truncated"`
}

func newGitStatusTool(deps Deps) (tool.Tool, error) {
	handler := func(ctx adkagent.Context, _ gitStatusArgs) (GitResult, error) {
		if err := authorize(ctx, deps, "git_status", "git status", nil); err != nil {
			return GitResult{}, err
		}
		return runGit(ctx, deps.Workspace, "--no-optional-locks", "status", "--short", "--branch")
	}
	return functiontool.New(functiontool.Config{
		Name:        "git_status",
		Description: "Show git working tree status (short format).",
	}, handler)
}

func newGitDiffTool(deps Deps) (tool.Tool, error) {
	handler := func(ctx adkagent.Context, args gitDiffArgs) (GitResult, error) {
		summary := "git diff"
		if args.Staged {
			summary = "git diff --staged"
		}
		if err := authorize(ctx, deps, "git_diff", summary, map[string]any{
			"staged": args.Staged, "path": args.Path, "base": args.Base,
		}); err != nil {
			return GitResult{}, err
		}
		return GitDiff(ctx, deps.Workspace, args.Base, args.Path, args.Staged)
	}
	return functiontool.New(functiontool.Config{
		Name:        "git_diff",
		Description: "Show a git diff (unstaged or staged) as text.",
	}, handler)
}

func newGitLogTool(deps Deps) (tool.Tool, error) {
	handler := func(ctx adkagent.Context, args gitLogArgs) (GitResult, error) {
		limit := args.Limit
		if limit <= 0 {
			limit = 10
		}
		if limit > maxGitLogRows {
			limit = maxGitLogRows
		}
		if err := authorize(ctx, deps, "git_log", "git log", map[string]any{"limit": limit, "path": args.Path}); err != nil {
			return GitResult{}, err
		}
		cmdArgs := []string{"--no-optional-locks", "--literal-pathspecs", "log", "--oneline", "-n", fmt.Sprint(limit)}
		path, err := gitPath(deps.Workspace, args.Path)
		if err != nil {
			return GitResult{}, err
		}
		return runGit(ctx, deps.Workspace, append(cmdArgs, path...)...)
	}
	return functiontool.New(functiontool.Config{
		Name:        "git_log",
		Description: "Show recent commit history in one-line format.",
	}, handler)
}

func newGitCommitTool(deps Deps) (tool.Tool, error) {
	handler := func(ctx adkagent.Context, args gitCommitArgs) (GitResult, error) {
		if strings.TrimSpace(args.Message) == "" {
			return GitResult{}, fmt.Errorf("commit message is required")
		}
		if err := authorize(ctx, deps, "git_commit", "Commit: "+args.Message, map[string]any{
			"message": args.Message, "all": args.All,
		}); err != nil {
			return GitResult{}, err
		}
		if args.All {
			if _, err := runGit(ctx, deps.Workspace, "add", "-A"); err != nil {
				return GitResult{}, err
			}
		}
		return runGit(ctx, deps.Workspace, "commit", "-m", args.Message)
	}
	return functiontool.New(functiontool.Config{
		Name:        "git_commit",
		Description: "Create a git commit. Requires approval; optionally stages all changes first.",
	}, handler)
}

// GitDiff produces a bounded diff for both tool calls and frontends.
func GitDiff(ctx context.Context, workspace, base, path string, staged bool) (GitResult, error) {
	if strings.HasPrefix(base, "-") {
		return GitResult{}, fmt.Errorf("git diff base must be a revision")
	}
	pathArgs, err := gitPath(workspace, path)
	if err != nil {
		return GitResult{}, err
	}
	args := []string{"--no-optional-locks", "--literal-pathspecs", "diff", "--no-color", "--no-ext-diff", "--no-textconv"}
	if staged {
		args = append(args, "--staged")
	}
	if base != "" {
		args = append(args, base)
	}
	if len(pathArgs) == 0 {
		pathArgs = []string{"--"}
	}
	return runGit(ctx, workspace, append(args, pathArgs...)...)
}

// GitWorkingTreeDiff includes index and working tree changes, even before the first commit.
func GitWorkingTreeDiff(ctx context.Context, workspace string) (GitResult, error) {
	staged, err := GitDiff(ctx, workspace, "", "", true)
	if err != nil {
		return GitResult{}, err
	}
	unstaged, err := GitDiff(ctx, workspace, "", "", false)
	if err != nil {
		return GitResult{}, err
	}
	if staged.Output != "" && unstaged.Output != "" && !strings.HasSuffix(staged.Output, "\n") {
		staged.Output += "\n"
	}
	return GitResult{Output: staged.Output + unstaged.Output, Truncated: staged.Truncated || unstaged.Truncated}, nil
}

func gitPath(workspace, path string) ([]string, error) {
	if path == "" {
		return nil, nil
	}
	abs, err := resolvePath(workspace, path)
	if err != nil {
		return nil, err
	}
	relative, err := filepath.Rel(workspace, abs)
	if err != nil {
		return nil, err
	}
	return []string{"--", filepath.ToSlash(relative)}, nil
}

func runGit(ctx context.Context, workspace string, args ...string) (GitResult, error) {
	cctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", args...)
	cmd.Dir = workspace
	out := &limitedBuffer{limit: maxGitBytes + 1}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	text, truncated := textutil.Bytes(out.String(), maxGitBytes, textutil.Truncation)
	result := GitResult{Output: text, Truncated: truncated || out.truncated}
	if cctx.Err() != nil {
		return result, cctx.Err()
	}
	if err != nil {
		msg := strings.TrimSpace(text)
		if msg == "" {
			return result, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return result, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return result, nil
}
