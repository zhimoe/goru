package coding

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/tools"
)

// RegisterGitAndPlan registers git_status, git_diff, git_log, git_commit, and update_plan.
func RegisterGitAndPlan(reg *tools.Registry, opts Options) {
	ws := opts.Workspace
	runGit := func(ctx context.Context, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = ws
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("git %s: %v\n%s", strings.Join(args, " "), err, string(out))
		}
		return string(out), nil
	}

	reg.Register(&tools.FuncTool{
		ToolName:   "git_status",
		ToolDesc:   "Show working tree git status.",
		ToolParams: map[string]any{"type": "object", "properties": map[string]any{}},
		Risk:       protocol.RiskRead,
		Parallel:   true,
		ExecuteFn: func(ctx context.Context, _ map[string]any) (string, error) {
			return runGit(ctx, "status", "--short", "--branch")
		},
	})

	reg.Register(&tools.FuncTool{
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
			gArgs := []string{"diff"}
			if staged, _ := args["staged"].(bool); staged {
				gArgs = append(gArgs, "--cached")
			}
			if p := stringArg(args, "path"); p != "" {
				gArgs = append(gArgs, "--", p)
			}
			return runGit(ctx, gArgs...)
		},
	})

	reg.Register(&tools.FuncTool{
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

	reg.Register(&tools.FuncTool{
		ToolName: "git_commit",
		ToolDesc: "Stage all changes (or specified paths) and create a git commit.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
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
			if _, err := runGit(ctx, "add", "-A"); err != nil {
				return "", err
			}
			return runGit(ctx, "commit", "-m", msg)
		},
	})

	reg.Register(&tools.FuncTool{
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
