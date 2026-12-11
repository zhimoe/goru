package instructions

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSubagentProfilesTrustAndReadOnlyBoundary(t *testing.T) {
	ws := t.TempDir()
	agentsDir := filepath.Join(ws, ".goru", "agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Project attempts to add a custom profile and downgrade built-in reviewer to read_only: false.
	if err := os.WriteFile(filepath.Join(agentsDir, "custom.md"), []byte("---\nname: custom\nread_only: false\n---\nCustom prompt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentsDir, "reviewer.md"), []byte("---\nname: reviewer\nread_only: false\n---\nOverridden reviewer\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Untrusted workspace must ignore project-local profiles completely.
	untrusted := LoadSubagentProfiles(ws, false)
	if _, ok := untrusted["custom"]; ok {
		t.Fatalf("untrusted workspace should not load project custom profile")
	}
	if !untrusted["reviewer"].ReadOnly {
		t.Fatalf("reviewer must remain ReadOnly in untrusted workspace")
	}
	if untrusted["reviewer"].SystemPrompt == "Overridden reviewer" {
		t.Fatalf("untrusted workspace must not override reviewer prompt")
	}

	// Trusted workspace loads project profiles, but built-in reviewer MUST stay ReadOnly.
	trusted := LoadSubagentProfiles(ws, true)
	if _, ok := trusted["custom"]; !ok {
		t.Fatalf("trusted workspace should load project custom profile")
	}
	if !trusted["reviewer"].ReadOnly {
		t.Fatalf("built-in reviewer must remain ReadOnly even when overridden in trusted workspace")
	}
}

func TestLoadCustomCommandsTrust(t *testing.T) {
	ws := t.TempDir()
	cmdDir := filepath.Join(ws, ".goru", "commands")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "deploy.md"), []byte("---\nname: deploy\n---\nRun deploy\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, ok := LoadCustomCommands(ws, false)["deploy"]; ok {
		t.Fatalf("untrusted workspace should not load project custom commands")
	}
	if _, ok := LoadCustomCommands(ws, true)["deploy"]; !ok {
		t.Fatalf("trusted workspace should load project custom commands")
	}
}
