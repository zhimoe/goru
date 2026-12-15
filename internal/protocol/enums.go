package protocol

import "fmt"

type RiskLevel string

func (v RiskLevel) Validate() error {
	switch v {
	case "read", "write", "exec":
		return nil
	}
	return fmt.Errorf("invalid RiskLevel %q", v)
}

func ParseRiskLevel(raw string) (RiskLevel, error) {
	v := RiskLevel(raw)
	if err := v.Validate(); err != nil {
		return "", err
	}
	return v, nil
}

type ToolStatus string

func (v ToolStatus) Validate() error {
	switch v {
	case "ok", "started", "denied", "error", "timeout", "exit_error":
		return nil
	}
	return fmt.Errorf("invalid ToolStatus %q", v)
}

func ParseToolStatus(raw string) (ToolStatus, error) {
	v := ToolStatus(raw)
	if err := v.Validate(); err != nil {
		return "", err
	}
	return v, nil
}

type RunStatus string

func (v RunStatus) Validate() error {
	switch v {
	case "queued", "running", "finished", "interrupted":
		return nil
	}
	return fmt.Errorf("invalid RunStatus %q", v)
}

func ParseRunStatus(raw string) (RunStatus, error) {
	v := RunStatus(raw)
	if err := v.Validate(); err != nil {
		return "", err
	}
	return v, nil
}

type StopReason string

func (v StopReason) Validate() error {
	switch v {
	case "end_turn", "stop", "stop_sequence", "length", "max_tokens", "tool_use", "tool_calls", "function_call", "content_filter", "refusal", "pause_turn", "model_context_window_exceeded", "cancelled", "cost_limit", "loop_detected", "max_turns", "error", "lease_expired", "other":
		return nil
	}
	return fmt.Errorf("invalid StopReason %q", v)
}

func ParseStopReason(raw string) (StopReason, error) {
	v := StopReason(raw)
	if err := v.Validate(); err != nil {
		return "", err
	}
	return v, nil
}

func (r TurnRun) Validate() error {
	if err := r.Status.Validate(); err != nil {
		return err
	}
	if r.StopReason != "" {
		return r.StopReason.Validate()
	}
	return nil
}
