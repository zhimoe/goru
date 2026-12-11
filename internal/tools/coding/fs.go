package coding

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zhimoe/goru/internal/diff"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/tools"
)

// FileMutationHook is invoked once after a file mutation succeeds, receiving the
// pre-mutation snapshot (read before writing) and post-mutation content for rewind recording.
type FileMutationHook func(ctx context.Context, absPath string, before []byte, beforeExist bool, after []byte, afterExist bool)

// Options configures the built-in coding tools.
type Options struct {
	Workspace    string
	OnFileMutate FileMutationHook
	OnPlanUpdate func(ctx context.Context, items []protocol.PlanItem)
}

func resolvePath(workspace, raw string) string {
	if raw == "" {
		return workspace
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	return filepath.Clean(filepath.Join(workspace, raw))
}

func intArg(args map[string]any, key string, def int) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// RegisterFilesystem registers read_file, write_file, edit_file, delete_file, move_file, and list_dir.
func RegisterFilesystem(reg *tools.Registry, opts Options) {
	ws := opts.Workspace

	reg.Register(&tools.FuncTool{
		ToolName: "read_file",
		ToolDesc: "Read a file with line numbers. Supports optional start_line and end_line (1-based).",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":       map[string]any{"type": "string", "description": "File path (relative to workspace or absolute)"},
				"start_line": map[string]any{"type": "integer", "description": "1-based start line"},
				"end_line":   map[string]any{"type": "integer", "description": "1-based inclusive end line"},
			},
			"required": []string{"path"},
		},
		Risk:     protocol.RiskRead,
		Parallel: true,
		ExecuteFn: func(_ context.Context, args map[string]any) (string, error) {
			p, _ := args["path"].(string)
			abs := resolvePath(ws, p)
			data, err := os.ReadFile(abs)
			if err != nil {
				return "", err
			}
			lines := strings.Split(string(data), "\n")
			start := max(1, intArg(args, "start_line", 1))
			end := intArg(args, "end_line", min(len(lines), start+499))
			if end > len(lines) {
				end = len(lines)
			}
			if start > len(lines) {
				return fmt.Sprintf("(file has %d lines; start_line=%d is past EOF)", len(lines), start), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "File: %s (lines %d-%d of %d)\n", p, start, end, len(lines))
			for i := start - 1; i < end; i++ {
				fmt.Fprintf(&b, "%4d | %s\n", i+1, lines[i])
			}
			return b.String(), nil
		},
	})

	reg.Register(&tools.FuncTool{
		ToolName: "write_file",
		ToolDesc: "Create or overwrite a file with the given content.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":    map[string]any{"type": "string", "description": "Target file path"},
				"content": map[string]any{"type": "string", "description": "Full file content"},
			},
			"required": []string{"path", "content"},
		},
		Risk:     protocol.RiskWrite,
		Parallel: false,
		PreviewFn: func(args map[string]any) string {
			p, _ := args["path"].(string)
			content, _ := args["content"].(string)
			var oldBytes []byte
			if b, err := os.ReadFile(resolvePath(ws, p)); err == nil {
				oldBytes = b
			}
			return diff.Unified(p, string(oldBytes), content)
		},
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			p, ok := args["path"].(string)
			if !ok || strings.TrimSpace(p) == "" {
				return "", fmt.Errorf("path must be a non-empty string")
			}
			rawContent, present := args["content"]
			if !present {
				return "", fmt.Errorf("content is required")
			}
			content, ok := rawContent.(string)
			if !ok {
				return "", fmt.Errorf("content must be a string")
			}
			abs := resolvePath(ws, p)
			before, err := os.ReadFile(abs)
			beforeExist := false
			if err == nil {
				beforeExist = true
			} else if !errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("read before-image %s: %w", p, err)
			}
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				return "", err
			}
			if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
				return "", err
			}
			if opts.OnFileMutate != nil {
				opts.OnFileMutate(ctx, abs, before, beforeExist, []byte(content), true)
			}
			return fmt.Sprintf("Wrote %d bytes to %s", len(content), p), nil
		},
	})

	reg.Register(&tools.FuncTool{
		ToolName: "edit_file",
		ToolDesc: "Replace exact text target with replacement in an existing file.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":        map[string]any{"type": "string", "description": "Target file path"},
				"target":      map[string]any{"type": "string", "description": "Exact text to replace"},
				"replacement": map[string]any{"type": "string", "description": "Replacement text"},
				"replace_all": map[string]any{"type": "boolean", "description": "Replace all occurrences (default false)"},
			},
			"required": []string{"path", "target", "replacement"},
		},
		Risk:     protocol.RiskWrite,
		Parallel: false,
		PreviewFn: func(args map[string]any) string {
			p, _ := args["path"].(string)
			target, _ := args["target"].(string)
			repl, _ := args["replacement"].(string)
			all, _ := args["replace_all"].(bool)
			oldBytes, err := os.ReadFile(resolvePath(ws, p))
			if err != nil {
				return ""
			}
			oldStr := string(oldBytes)
			var next string
			if all {
				next = strings.ReplaceAll(oldStr, target, repl)
			} else {
				next = strings.Replace(oldStr, target, repl, 1)
			}
			return diff.Unified(p, oldStr, next)
		},
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			p, _ := args["path"].(string)
			target, _ := args["target"].(string)
			repl, _ := args["replacement"].(string)
			all, _ := args["replace_all"].(bool)
			if target == "" {
				return "", fmt.Errorf("target must not be empty")
			}
			abs := resolvePath(ws, p)
			before, err := os.ReadFile(abs)
			if err != nil {
				return "", err
			}
			oldStr := string(before)
			count := strings.Count(oldStr, target)
			if count == 0 {
				return "", fmt.Errorf("target text not found in %s", p)
			}
			var next string
			if all {
				next = strings.ReplaceAll(oldStr, target, repl)
			} else {
				if count > 1 {
					return "", fmt.Errorf("target appears %d times in %s; provide more context or set replace_all=true", count, p)
				}
				next = strings.Replace(oldStr, target, repl, 1)
			}
			if err := os.WriteFile(abs, []byte(next), 0o644); err != nil {
				return "", err
			}
			if opts.OnFileMutate != nil {
				opts.OnFileMutate(ctx, abs, before, true, []byte(next), true)
			}
			return fmt.Sprintf("Edited %s successfully", p), nil
		},
	})

	reg.Register(&tools.FuncTool{
		ToolName: "delete_file",
		ToolDesc: "Delete a file from the workspace.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "File path to delete"},
			},
			"required": []string{"path"},
		},
		Risk:     protocol.RiskWrite,
		Parallel: false,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			p, ok := args["path"].(string)
			if !ok || strings.TrimSpace(p) == "" {
				return "", fmt.Errorf("path must be a non-empty string")
			}
			abs := resolvePath(ws, p)
			before, err := os.ReadFile(abs)
			beforeExist := false
			if err == nil {
				beforeExist = true
			} else if !errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("read before-image %s: %w", p, err)
			}
			if err := os.Remove(abs); err != nil {
				return "", err
			}
			if opts.OnFileMutate != nil {
				opts.OnFileMutate(ctx, abs, before, beforeExist, nil, false)
			}
			return fmt.Sprintf("Deleted %s", p), nil
		},
	})

	reg.Register(&tools.FuncTool{
		ToolName: "move_file",
		ToolDesc: "Move or rename a file.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"source":      map[string]any{"type": "string", "description": "Source path"},
				"destination": map[string]any{"type": "string", "description": "Destination path"},
			},
			"required": []string{"source", "destination"},
		},
		Risk:     protocol.RiskWrite,
		Parallel: false,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			src, okSrc := args["source"].(string)
			dst, okDst := args["destination"].(string)
			if !okSrc || strings.TrimSpace(src) == "" || !okDst || strings.TrimSpace(dst) == "" {
				return "", fmt.Errorf("source and destination must be non-empty strings")
			}
			absSrc := resolvePath(ws, src)
			absDst := resolvePath(ws, dst)
			beforeSrc, err := os.ReadFile(absSrc)
			if err != nil {
				return "", fmt.Errorf("read source %s: %w", src, err)
			}
			beforeDst, errDst := os.ReadFile(absDst)
			dstExist := false
			if errDst == nil {
				dstExist = true
			} else if !errors.Is(errDst, os.ErrNotExist) {
				return "", fmt.Errorf("read destination %s: %w", dst, errDst)
			}
			if err := os.MkdirAll(filepath.Dir(absDst), 0o755); err != nil {
				return "", err
			}
			if err := os.Rename(absSrc, absDst); err != nil {
				return "", err
			}
			if opts.OnFileMutate != nil {
				opts.OnFileMutate(ctx, absSrc, beforeSrc, true, nil, false)
				opts.OnFileMutate(ctx, absDst, beforeDst, dstExist, beforeSrc, true)
			}
			return fmt.Sprintf("Moved %s -> %s", src, dst), nil
		},
	})

	reg.Register(&tools.FuncTool{
		ToolName: "list_dir",
		ToolDesc: "List entries in a directory.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "Directory path (default workspace root)"},
			},
		},
		Risk:     protocol.RiskRead,
		Parallel: true,
		ExecuteFn: func(_ context.Context, args map[string]any) (string, error) {
			p, _ := args["path"].(string)
			abs := resolvePath(ws, p)
			entries, err := os.ReadDir(abs)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() {
					name += "/"
				}
				b.WriteString(name + "\n")
			}
			return b.String(), nil
		},
	})
}
