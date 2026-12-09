package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"github.com/zhimoe/aglet/internal/lsp"
	"github.com/zhimoe/aglet/internal/permissions"
)

type lspArgs struct {
	Path string `json:"path" jsonschema:"Workspace-relative path of the source file to diagnose."`
}

func newLSPTool(deps Deps) (tool.Tool, error) {
	handler := func(ctx adkagent.Context, args lspArgs) (lsp.Result, error) {
		abs, err := resolvePath(deps.Workspace, args.Path)
		if err != nil {
			return lsp.Result{}, err
		}
		ext := strings.ToLower(filepath.Ext(abs))
		server, ok := deps.LSPServers[ext]
		if !ok {
			return lsp.Result{}, fmt.Errorf("no language server configured for %q", ext)
		}
		target := policyPath(deps.Workspace, abs)
		if err := authorizeRequest(ctx, deps, permissions.ApprovalRequest{
			ToolName: "lsp_diagnostics", Summary: "Get diagnostics for " + args.Path,
			Path: target, Args: map[string]any{"path": args.Path},
		}); err != nil {
			return lsp.Result{}, err
		}
		resolved, err := resolvePath(deps.Workspace, args.Path)
		if err != nil {
			return lsp.Result{}, err
		}
		if resolved != abs || policyPath(deps.Workspace, abs) != target {
			return lsp.Result{}, fmt.Errorf("file path changed while waiting for approval")
		}
		document, err := readWorkspaceFile(deps.Workspace, target, lsp.MaxDocumentBytes)
		if err != nil {
			return lsp.Result{}, err
		}
		timeout := 30 * time.Second
		if server.TimeoutSec > 0 {
			timeout = time.Duration(min(server.TimeoutSec, 120)) * time.Second
		}
		runCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return lsp.Diagnose(runCtx, deps.Workspace, filepath.Join(deps.Workspace, filepath.FromSlash(target)), server.LanguageID, string(document), server.Command, server.Args)
	}
	return functiontool.New(functiontool.Config{
		Name: "lsp_diagnostics", Description: "Return diagnostics for a workspace file from its configured language server. Line and column are zero-based.",
	}, handler)
}
