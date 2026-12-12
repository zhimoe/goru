package llm

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/zhimoe/goru/internal/protocol"
)

// AnthropicProvider implements streaming Anthropic Messages API (/v1/messages).
type AnthropicProvider struct {
	BaseURL string
	APIKey  string
	Headers map[string]string
	Client  *http.Client
}

func (p *AnthropicProvider) Name() string { return "anthropic" }

type antRequest struct {
	Model       string       `json:"model"`
	System      string       `json:"system,omitempty"`
	Messages    []antMessage `json:"messages"`
	Tools       []antTool    `json:"tools,omitempty"`
	MaxTokens   int          `json:"max_tokens"`
	Temperature *float64     `json:"temperature,omitempty"`
	Stream      bool         `json:"stream"`
}

type antMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type antTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type antSSEEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		Usage struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage *struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

func (p *AnthropicProvider) Stream(ctx context.Context, req Request, onDelta func(Delta)) (Response, error) {
	msgs := make([]antMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case protocol.RoleUser:
			if len(m.Images) == 0 {
				msgs = append(msgs, antMessage{Role: "user", Content: m.Content})
			} else {
				blocks := make([]map[string]any, 0, len(m.Images)+1)
				for _, img := range m.Images {
					blocks = append(blocks, map[string]any{
						"type": "image",
						"source": map[string]any{
							"type":       "base64",
							"media_type": cmp.Or(img.MIMEType, "image/png"),
							"data":       img.Data,
						},
					})
				}
				if m.Content != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
				}
				msgs = append(msgs, antMessage{Role: "user", Content: blocks})
			}
		case protocol.RoleAssistant:
			var blocks []map[string]any
			if m.Content != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				input := tc.Arguments
				if input == nil {
					input = map[string]any{}
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Name,
					"input": input,
				})
			}
			if len(blocks) > 0 {
				msgs = append(msgs, antMessage{Role: "assistant", Content: blocks})
			}
		case protocol.RoleTool:
			if m.ToolRes != nil {
				block := map[string]any{
					"type":        "tool_result",
					"tool_use_id": m.ToolRes.ToolCallID,
					"content":     m.ToolRes.Content,
				}
				if m.ToolRes.IsError {
					block["is_error"] = true
				}
				// Merge consecutive tool_result blocks into the same user message per Anthropic API rules.
				if n := len(msgs); n > 0 && msgs[n-1].Role == "user" {
					if prevBlocks, ok := msgs[n-1].Content.([]map[string]any); ok {
						msgs[n-1].Content = append(prevBlocks, block)
						continue
					}
				}
				msgs = append(msgs, antMessage{Role: "user", Content: []map[string]any{block}})
			}
		}
	}

	var tools []antTool
	for _, t := range req.Tools {
		schema := t.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		tools = append(tools, antTool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: schema,
		})
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	payload := antRequest{
		Model:       req.Model,
		System:      req.System,
		Messages:    msgs,
		Tools:       tools,
		MaxTokens:   maxTokens,
		Temperature: req.Temperature,
		Stream:      true,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return Response{}, fmt.Errorf("marshal anthropic request: %w", err)
	}

	url := strings.TrimRight(p.BaseURL, "/") + "/v1/messages"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return Response{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("x-api-key", p.APIKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	for k, v := range p.Headers {
		httpReq.Header.Set(k, v)
	}
	for k, v := range req.ExtraHeaders {
		httpReq.Header.Set(k, v)
	}

	httpResp, err := p.Client.Do(httpReq)
	if err != nil {
		return Response{}, err
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(httpResp.Body, 8192))
		return Response{}, ClassifyHTTPStatus("anthropic", httpResp.StatusCode, httpResp.Header, string(errBody))
	}

	var (
		textBuf     strings.Builder
		thinkingBuf strings.Builder
		stopReason  string
		usage       protocol.Usage
	)
	type partialBlock struct {
		kind string
		id   string
		name string
		json strings.Builder
	}
	blocks := make(map[int]*partialBlock)
	maxIdx := -1

	scanner := bufio.NewScanner(httpResp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "" {
			continue
		}
		var evt antSSEEvent
		if err := json.Unmarshal([]byte(data), &evt); err != nil {
			return Response{}, fmt.Errorf("decode anthropic stream event: %w", err)
		}
		switch evt.Type {
		case "error":
			return Response{}, fmt.Errorf("anthropic stream returned an error event")
		case "message_start":
			if evt.Message != nil {
				usage.InputTokens = evt.Message.Usage.InputTokens
				usage.OutputTokens = evt.Message.Usage.OutputTokens
				usage.CacheReadTokens = evt.Message.Usage.CacheReadInputTokens
				usage.CacheWriteTokens = evt.Message.Usage.CacheCreationInputTokens
			}
		case "content_block_start":
			if evt.ContentBlock != nil {
				blocks[evt.Index] = &partialBlock{
					kind: evt.ContentBlock.Type,
					id:   evt.ContentBlock.ID,
					name: evt.ContentBlock.Name,
				}
				if evt.Index > maxIdx {
					maxIdx = evt.Index
				}
			}
		case "content_block_delta":
			if evt.Delta == nil {
				continue
			}
			switch evt.Delta.Type {
			case "text_delta":
				textBuf.WriteString(evt.Delta.Text)
				if onDelta != nil {
					onDelta(Delta{Text: evt.Delta.Text})
				}
			case "thinking_delta":
				thinkingBuf.WriteString(evt.Delta.Thinking)
				if onDelta != nil {
					onDelta(Delta{Thinking: evt.Delta.Thinking})
				}
			case "input_json_delta":
				if b, ok := blocks[evt.Index]; ok {
					b.json.WriteString(evt.Delta.PartialJSON)
				}
			}
		case "message_delta":
			if evt.Delta != nil && evt.Delta.StopReason != "" {
				stopReason = evt.Delta.StopReason
			}
			if evt.Usage != nil && evt.Usage.OutputTokens > 0 {
				usage.OutputTokens = evt.Usage.OutputTokens
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return Response{}, fmt.Errorf("read anthropic stream: %w", err)
	}

	if stopReason == "" {
		return Response{}, fmt.Errorf("incomplete anthropic stream: missing stop reason")
	}
	var toolCalls []protocol.ToolCall
	for i := 0; i <= maxIdx; i++ {
		b, ok := blocks[i]
		if !ok || b.kind != "tool_use" {
			continue
		}
		raw := strings.TrimSpace(b.json.String())
		parsed := make(map[string]any)
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &parsed); err != nil || parsed == nil {
				return Response{}, fmt.Errorf("invalid tool arguments at index %d: expected JSON object", i)
			}
		}
		toolCalls = append(toolCalls, protocol.ToolCall{
			ID:        cmp.Or(b.id, fmt.Sprintf("toolu_%d", i)),
			Name:      b.name,
			Arguments: parsed,
			RawArgs:   raw,
		})
	}

	usage.CostUSD = EstimateCost(req.Model, usage)
	return Response{
		Text:       textBuf.String(),
		Thinking:   thinkingBuf.String(),
		ToolCalls:  toolCalls,
		Usage:      usage,
		StopReason: cmp.Or(stopReason, "end_turn"),
	}, nil
}
