package mcp

import (
	"context"
	"fmt"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (m *Manager) session(server string) (*mcpsdk.ClientSession, error) {
	session := m.sessions[server]
	if session == nil {
		return nil, fmt.Errorf("MCP server %q is unavailable", server)
	}
	return session, nil
}

func (m *Manager) Resources(ctx context.Context, server string) ([]*mcpsdk.Resource, error) {
	session, err := m.session(server)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	out := make([]*mcpsdk.Resource, 0)
	for resource, err := range session.Resources(ctx, nil) {
		if err != nil {
			return nil, err
		}
		out = append(out, resource)
	}
	return out, nil
}

func (m *Manager) ReadResource(ctx context.Context, server, uri string) (*mcpsdk.ReadResourceResult, error) {
	session, err := m.session(server)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return session.ReadResource(ctx, &mcpsdk.ReadResourceParams{URI: uri})
}

func (m *Manager) Prompts(ctx context.Context, server string) ([]*mcpsdk.Prompt, error) {
	session, err := m.session(server)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	out := make([]*mcpsdk.Prompt, 0)
	for prompt, err := range session.Prompts(ctx, nil) {
		if err != nil {
			return nil, err
		}
		out = append(out, prompt)
	}
	return out, nil
}

func (m *Manager) GetPrompt(ctx context.Context, server, name string, args map[string]string) (*mcpsdk.GetPromptResult, error) {
	session, err := m.session(server)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return session.GetPrompt(ctx, &mcpsdk.GetPromptParams{Name: name, Arguments: args})
}
