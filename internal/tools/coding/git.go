package coding

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhimoe/mote/internal/proc"
	"github.com/zhimoe/mote/internal/protocol"
	"github.com/zhimoe/mote/internal/tools"
	"github.com/zhimoe/mote/internal/workspace"
)

func isGitRepo(dir string) bool {
	cur, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

// RegisterGitAndPlan registers git_status, git_diff, git_log, git_commit, and update_plan.
func RegisterGitAndPlan(reg *tools.Registry, opts Options) {
	ws := opts.Workspace
	runGit := func(ctx context.Context, args ...string) (string, error) {
		if !isGitRepo(ws) {
			return "", fmt.Errorf("not a git repository: %s", ws)
		}
		cmd, err := opts.Sandbox.Command(ctx, "git", args...)
		if err != nil {
			return "", err
		}
		proc.ConfigureGroup(cmd)
		cmd.Dir = ws
		buf := proc.NewBoundedBuffer(0)
		cmd.Stdout = buf
		cmd.Stderr = buf
		if err = cmd.Start(); err == nil {
			_ = proc.AttachGroup(cmd)
			err = cmd.Wait()
			proc.ReleaseGroup(cmd)
		}
		out := buf.String()
		if err != nil {
			return "", fmt.Errorf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out, nil
	}

	reg.MustRegister(&tools.FuncTool{
		ToolName:   "git_status",
		ToolDesc:   "Show working tree git status.",
		ToolParams: map[string]any{"type": "object", "properties": map[string]any{}},
		Risk:       protocol.RiskRead,
		Parallel:   true,
		ExecuteFn: func(ctx context.Context, _ map[string]any) (string, error) {
			return runGit(ctx, "status", "--short", "--branch")
		},
	})

	reg.MustRegister(&tools.FuncTool{
		ToolName: "git_diff",
		ToolDesc: "Show git diff (optionally staged or for a specific path).",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"staged": map[string]any{"type": "boolean", "description": "Show staged diff"},
				"path":   map[string]any{"type": "string", "description": "Optional path filter"},
			},
		},
		Risk:     protocol.RiskRead,
		Parallel: true,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			gArgs := []string{"--no-pager", "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--relative"}
			if staged, _ := args["staged"].(bool); staged {
				gArgs = append(gArgs, "--cached")
			}
			gArgs = append(gArgs, "--")
			if p := stringArg(args, "path"); p != "" {
				rel, err := workspace.Relative(ws, p)
				if err != nil || strings.HasPrefix(rel, "-") {
					return "", fmt.Errorf("invalid diff path %q", p)
				}
				if rel != "." {
					gArgs = append(gArgs, rel)
				}
			}
			return runGit(ctx, gArgs...)
		},
	})

	reg.MustRegister(&tools.FuncTool{
		ToolName: "git_log",
		ToolDesc: "Show recent git commits.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"limit": map[string]any{"type": "integer", "description": "Number of commits (default 15)"},
			},
		},
		Risk:     protocol.RiskRead,
		Parallel: true,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			n := intArg(args, "limit", 15)
			return runGit(ctx, "log", fmt.Sprintf("-n%d", n), "--oneline", "--decorate")
		},
	})

	reg.MustRegister(&tools.FuncTool{
		ToolName: "git_commit",
		ToolDesc: "Commit staged changes only. With paths, stage and commit only those literal workspace paths.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"paths":   map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": "string"}},
				"message": map[string]any{"type": "string", "description": "Commit message"},
			},
			"required": []string{"message"},
		},
		Risk:     protocol.RiskExec,
		Parallel: false,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			msg := stringArg(args, "message")
			if strings.TrimSpace(msg) == "" {
				return "", fmt.Errorf("commit message is required")
			}
			if raw, exists := args["paths"]; exists {
				list, _ := raw.([]any)
				if names, ok := raw.([]string); ok {
					for _, name := range names {
						list = append(list, name)
					}
				}
				if len(list) == 0 {
					return "", fmt.Errorf("paths must be a non-empty array")
				}
				var paths []string
				for _, v := range list {
					path, _ := v.(string)
					rel, err := workspace.Relative(ws, path)
					if err != nil || rel == "." {
						return "", fmt.Errorf("invalid commit path %q", path)
					}
					paths = append(paths, rel)
				}
				if _, err := runGit(ctx, append([]string{"--literal-pathspecs", "add", "--"}, paths...)...); err != nil {
					return "", err
				}
				return runGit(ctx, append([]string{"--literal-pathspecs", "commit", "--only", "-m", msg, "--"}, paths...)...)
			}
			return runGit(ctx, "commit", "-m", msg)
		},
	})

	reg.MustRegister(&tools.FuncTool{
		ToolName: "update_plan",
		ToolDesc: "Update the structured task plan shown to the user.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"items": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"id":     map[string]any{"type": "string"},
							"title":  map[string]any{"type": "string"},
							"status": map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "completed", "failed"}},
						},
						"required": []string{"title", "status"},
					},
				},
			},
			"required": []string{"items"},
		},
		Risk:     protocol.RiskRead,
		Parallel: false,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			raw, _ := args["items"].([]any)
			items := make([]protocol.PlanItem, 0, len(raw))
			for i, entry := range raw {
				m, ok := entry.(map[string]any)
				if !ok {
					continue
				}
				id, _ := m["id"].(string)
				if id == "" {
					id = fmt.Sprintf("%d", i+1)
				}
				title, _ := m["title"].(string)
				status, _ := m["status"].(string)
				items = append(items, protocol.PlanItem{ID: id, Title: title, Status: status})
			}
			if opts.OnPlanUpdate != nil {
				opts.OnPlanUpdate(ctx, items)
			}
			return fmt.Sprintf("Plan updated (%d items)", len(items)), nil
		},
	})
}
