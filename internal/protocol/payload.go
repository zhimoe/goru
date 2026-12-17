package protocol

func TextPayload(text string) map[string]any { return map[string]any{"text": text} }

func UsagePayload(step Usage, total float64) map[string]any {
	payload := map[string]any{"input_tokens": step.InputTokens, "output_tokens": step.OutputTokens, "cost_usd": step.CostUSD, "total_cost": total}
	if step.CacheReadTokens > 0 {
		payload["cache_read_tokens"] = step.CacheReadTokens
	}
	if step.CacheWriteTokens > 0 {
		payload["cache_write_tokens"] = step.CacheWriteTokens
	}
	if step.ReasoningTokens > 0 {
		payload["reasoning_tokens"] = step.ReasoningTokens
	}
	return payload
}

func CallPayload(call ToolCall, risk string) map[string]any {
	return map[string]any{"call_id": call.ID, "tool_name": call.Name, "risk_level": risk, "args": call.Arguments}
}

func ResultPayload(call ToolCall, result ToolResult, status ToolStatus) map[string]any {
	return map[string]any{
		"call_id": call.ID, "tool_name": call.Name, "is_error": result.IsError,
		"duration_ms": result.DurationMS, "content": result.Content, "spill_path": result.SpillPath,
		"status": string(status), "exit_code": result.ExitCode, "timed_out": result.TimedOut,
	}
}
