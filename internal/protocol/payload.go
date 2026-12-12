package protocol

func TextPayload(text string) map[string]any { return map[string]any{"text": text} }

func UsagePayload(step Usage, total float64) map[string]any {
	return map[string]any{"input_tokens": step.InputTokens, "output_tokens": step.OutputTokens, "cost_usd": step.CostUSD, "total_cost": total}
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
