package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	diffutil "github.com/zhimoe/aglet/internal/diff"
	"github.com/zhimoe/aglet/internal/permissions"
)

type deleteFileArgs struct {
	Path string `json:"path" jsonschema:"Existing file path relative to the workspace."`
}

type moveFileArgs struct {
	Source      string `json:"source" jsonschema:"Existing file path relative to the workspace."`
	Destination string `json:"destination" jsonschema:"New file path relative to the workspace. Must not exist."`
}

type fileActionResult struct {
	Path string `json:"path"`
}

func newDeleteFileTool(deps Deps) (tool.Tool, error) {
	handler := func(ctx adkagent.Context, args deleteFileArgs) (fileActionResult, error) {
		target, err := openFileTarget(deps.Workspace, args.Path)
		if err != nil {
			return fileActionResult{}, err
		}
		defer target.root.Close()
		if err := target.requireRegularSource(); err != nil {
			return fileActionResult{}, err
		}
		if err := authorizeRequest(ctx, deps, permissions.ApprovalRequest{
			ToolName: "delete_file", Summary: "Delete " + args.Path,
			Path: filepath.ToSlash(target.name), Args: map[string]any{"path": args.Path},
			Diff: diffutil.Unified(args.Path, string(target.data), "", 3),
		}); err != nil {
			return fileActionResult{}, err
		}
		fileWriteMu.Lock()
		defer fileWriteMu.Unlock()
		if err := ctx.Err(); err != nil {
			return fileActionResult{}, err
		}
		if err := target.verify(); err != nil {
			return fileActionResult{}, err
		}
		if err := target.root.Remove(target.name); err != nil {
			return fileActionResult{}, err
		}
		return fileActionResult{Path: args.Path}, nil
	}
	return functiontool.New(functiontool.Config{
		Name: "delete_file", Description: "Delete one regular file in the workspace. Directories and symbolic link targets are refused.",
	}, handler)
}

func newMoveFileTool(deps Deps) (tool.Tool, error) {
	handler := func(ctx adkagent.Context, args moveFileArgs) (fileActionResult, error) {
		source, err := openTarget(deps.Workspace, args.Source, true)
		if err != nil {
			return fileActionResult{}, err
		}
		defer source.root.Close()
		if err := source.requireRegularSource(); err != nil {
			return fileActionResult{}, err
		}
		dest, err := openTarget(deps.Workspace, args.Destination, true)
		if err != nil {
			return fileActionResult{}, err
		}
		defer dest.root.Close()
		if dest.info != nil {
			return fileActionResult{}, fmt.Errorf("destination %q already exists", args.Destination)
		}
		if err := authorizeRequest(ctx, deps, permissions.ApprovalRequest{
			ToolName: "move_file", Summary: fmt.Sprintf("Move %s to %s", args.Source, args.Destination),
			Path: filepath.ToSlash(source.name), Destination: filepath.ToSlash(dest.name),
			Args: map[string]any{"source": args.Source, "destination": args.Destination},
		}); err != nil {
			return fileActionResult{}, err
		}
		fileWriteMu.Lock()
		defer fileWriteMu.Unlock()
		if err := ctx.Err(); err != nil {
			return fileActionResult{}, err
		}
		if err := source.verify(); err != nil {
			return fileActionResult{}, err
		}
		if err := dest.verify(); err != nil {
			return fileActionResult{}, err
		}
		if err := dest.root.MkdirAll(filepath.Dir(dest.name), 0o755); err != nil {
			return fileActionResult{}, err
		}
		if err := source.root.Link(source.name, dest.name); err != nil {
			return fileActionResult{}, err
		}
		if err := source.root.Remove(source.name); err != nil {
			if actual, statErr := dest.root.Lstat(dest.name); statErr == nil && os.SameFile(actual, source.info) {
				err = errors.Join(err, dest.root.Remove(dest.name))
			}
			return fileActionResult{}, err
		}
		return fileActionResult{Path: args.Destination}, nil
	}
	return functiontool.New(functiontool.Config{
		Name: "move_file", Description: "Move one regular file inside the workspace, creating parent directories. Existing destinations are refused.",
	}, handler)
}

func (t *fileTarget) requireRegularSource() error {
	if t.info == nil {
		return &os.PathError{Op: "open", Path: t.requested, Err: os.ErrNotExist}
	}
	info, err := os.Lstat(t.requested)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(t.info, info) {
		return fmt.Errorf("%q must be a regular file path", t.requested)
	}
	return nil
}
