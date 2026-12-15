package config

import "testing"

func TestFileLimits(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil || cfg.Files != (FileLimits{MaxUploadBytes: 8 << 20, MaxSessionArtifacts: 32}) {
		t.Fatal(cfg.Files, err)
	}
	for _, limits := range []FileLimits{{MaxUploadBytes: -1}, {MaxUploadBytes: 1<<30 + 1}, {MaxSessionArtifacts: -1}} {
		cfg.Files = limits
		if err := cfg.Validate(); err == nil {
			t.Fatalf("accepted %+v", limits)
		}
	}
}
