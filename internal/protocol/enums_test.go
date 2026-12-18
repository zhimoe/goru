package protocol

import "testing"

func TestEnums(t *testing.T) {
	for _, v := range []string{"read", "write", "exec"} {
		if got, err := ParseRiskLevel(v); err != nil || string(got) != v {
			t.Error(v, err)
		}
	}
	for _, v := range []string{"", "unknown", " read"} {
		if _, err := ParseRiskLevel(v); err == nil {
			t.Error("accepted RiskLevel", v)
		}
	}
	for _, v := range []string{"ok", "started", "denied", "error", "timeout", "exit_error"} {
		if got, err := ParseToolStatus(v); err != nil || string(got) != v {
			t.Error(v, err)
		}
	}
	for _, v := range []string{"", "unknown", " read"} {
		if _, err := ParseToolStatus(v); err == nil {
			t.Error("accepted ToolStatus", v)
		}
	}
	for _, v := range []string{"queued", "running", "finished", "interrupted"} {
		if got, err := ParseRunStatus(v); err != nil || string(got) != v {
			t.Error(v, err)
		}
	}
	for _, v := range []string{"", "unknown", " read"} {
		if _, err := ParseRunStatus(v); err == nil {
			t.Error("accepted RunStatus", v)
		}
	}
	for _, v := range []string{"end_turn", "stop", "stop_sequence", "length", "max_tokens", "tool_use", "tool_calls", "function_call", "content_filter", "refusal", "pause_turn", "model_context_window_exceeded", "cancelled", "cost_limit", "loop_detected", "max_turns", "error", "lease_expired", "other"} {
		if got, err := ParseStopReason(v); err != nil || string(got) != v {
			t.Error(v, err)
		}
	}
	for _, v := range []string{"", "unknown", " read"} {
		if _, err := ParseStopReason(v); err == nil {
			t.Error("accepted StopReason", v)
		}
	}
}
