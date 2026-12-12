package config

import (
	"os"
	"path/filepath"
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

func TestConfigCannotRedirectWorkspace(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	t.Setenv("GORU_CONFIG_DIR", dir)
	cfg, _, err := Load(root, filepath.Join("..", "..", "config.example.json"), false)
	if err != nil || cfg.Workspace != root || cfg.Sandbox.Mode != "workspace-write" {
		t.Fatalf("example: %q, %v", cfg.Workspace, err)
	}
	project := filepath.Join(root, ".goru")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{dir, project} {
		file := filepath.Join(base, "config.json")
		for _, bad := range []string{`{"workspace":"../other"}`, `{"agent":{"max_truns":2}}`, `{"sandbox":{"mode":"typo"}}`} {
			if err := os.WriteFile(file, []byte(bad), 0600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := Load(root, "", true); err == nil {
				t.Fatalf("%s accepted %s", file, bad)
			}
		}
		if err := os.WriteFile(file, []byte(`{"workspace":"."}`), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, _, err = Load(root, "", true)
		if err != nil || cfg.Workspace != root {
			t.Fatalf("workspace changed: %q %v", cfg.Workspace, err)
		}
	}
}
