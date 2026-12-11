package config

import (
	"strings"
	"testing"
)

func TestConfigValidateBoundsAndModes(t *testing.T) {
	// Zero MaxParallelTools is valid (falls back to default at runtime).
	cfg := Default()
	cfg.Agent.MaxParallelTools = 0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected zero MaxParallelTools valid, got %v", err)
	}

	// Negative MaxParallelTools must fail naming the field.
	cfg = Default()
	cfg.Agent.MaxParallelTools = -2
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "agent.max_parallel_tools") {
		t.Fatalf("expected error mentioning agent.max_parallel_tools, got %v", err)
	}

	// Valid modes including yolo alias succeed.
	for _, m := range []string{"", "ask", "auto-edit", "read-only", "full-auto", "yolo", "YOLO"} {
		cfg = Default()
		cfg.Permissions.Mode = m
		if err := cfg.Validate(); err != nil {
			t.Fatalf("expected mode %q valid, got %v", m, err)
		}
	}

	// Invalid mode fails.
	cfg = Default()
	cfg.Permissions.Mode = "turbo-mode"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "permissions.mode") {
		t.Fatalf("expected invalid permissions.mode error, got %v", err)
	}
}
