package mcp

import (
	"context"
	"encoding/json"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/permissions"
	"github.com/zhimoe/aglet/internal/textutil"
)

type listArgs struct{}

type resourceArgs struct {
	URI string `json:"uri" jsonschema:"URI of the resource listed by this MCP server."`
}

type promptArgs struct {
	Name      string            `json:"name" jsonschema:"Prompt name listed by this MCP server."`
	Arguments map[string]string `json:"arguments,omitempty" jsonschema:"Values for the prompt's template arguments."`
}

func (m *Manager) capabilityTools(server string, cfg config.MCPServerConfig, session *mcpsdk.ClientSession, policy *permissions.Policy, approver permissions.Approver, used map[string]bool) ([]tool.Tool, error) {
	var out []tool.Tool
	if caps := session.InitializeResult().Capabilities; caps != nil {
		if caps.Resources != nil {
			list, err := capabilityTool(server, cfg, "list_resources", "List this MCP server's resources.", policy, approver, used,
				func(ctx context.Context, _ listArgs) ([]*mcpsdk.Resource, error) { return m.Resources(ctx, server) })
			if err != nil {
				return nil, err
			}
			read, err := capabilityTool(server, cfg, "read_resource", "Read a resource from this MCP server.", policy, approver, used,
				func(ctx context.Context, args resourceArgs) (*mcpsdk.ReadResourceResult, error) {
					return m.ReadResource(ctx, server, args.URI)
				})
			if err != nil {
				return nil, err
			}
			out = append(out, list, read)
		}
		if caps.Prompts != nil {
			list, err := capabilityTool(server, cfg, "list_prompts", "List this MCP server's prompt templates.", policy, approver, used,
				func(ctx context.Context, _ listArgs) ([]*mcpsdk.Prompt, error) { return m.Prompts(ctx, server) })
			if err != nil {
				return nil, err
			}
			get, err := capabilityTool(server, cfg, "get_prompt", "Retrieve a prompt template from this MCP server.", policy, approver, used,
				func(ctx context.Context, args promptArgs) (*mcpsdk.GetPromptResult, error) {
					return m.GetPrompt(ctx, server, args.Name, args.Arguments)
				})
			if err != nil {
				return nil, err
			}
			out = append(out, list, get)
		}
	}
	return out, nil
}

func capabilityTool[Args, Result any](server string, cfg config.MCPServerConfig, operation, description string,
	policy *permissions.Policy, approver permissions.Approver, used map[string]bool,
	run func(context.Context, Args) (Result, error),
) (tool.Tool, error) {
	name := uniqueToolName(cfg.ToolPrefix, server, operation, used)
	handler := func(ctx adkagent.Context, args Args) (map[string]any, error) {
		raw, err := json.Marshal(args)
		if err != nil {
			return nil, err
		}
		var arguments map[string]any
		if err := json.Unmarshal(raw, &arguments); err != nil {
			return nil, err
		}
		if err := policy.Authorize(ctx, permissions.ApprovalRequest{
			ToolName: name, Server: server, Agent: ctx.AgentName(), Summary: server + "/" + operation,
			Args: arguments, DefaultAllow: !cfg.NeedsConfirmation(),
		}, approver); err != nil {
			return nil, err
		}
		result, err := run(ctx, args)
		if err != nil {
			return nil, err
		}
		raw, err = json.Marshal(result)
		if err != nil {
			return nil, err
		}
		content, truncated := textutil.Bytes(string(raw), maxMCPResultBytes, textutil.Truncation)
		return map[string]any{"content": content, "truncated": truncated}, nil
	}
	return functiontool.New(functiontool.Config{Name: name, Description: description}, handler)
}
