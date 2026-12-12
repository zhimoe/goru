package security

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/zhimoe/goru/internal/config"
)

type trustFile struct {
	TrustedWorkspaces []string `json:"trusted_workspaces"`
}

func trustFilePath() string {
	return filepath.Join(config.ConfigDir(), "trust.json")
}

// IsWorkspaceTrusted returns true if the exact absolute workspace path is recorded in trust.json.
func IsWorkspaceTrusted(workspace string) bool {
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return false
	}
	data, err := os.ReadFile(trustFilePath())
	if err != nil {
		return false
	}
	var tf trustFile
	if err := json.Unmarshal(data, &tf); err != nil {
		return false
	}
	return slices.Contains(tf.TrustedWorkspaces, abs)
}

// TrustWorkspace persists workspace as trusted in ~/.config/goru/trust.json.
func TrustWorkspace(workspace string) error {
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return err
	}
	path := trustFilePath()
	var tf trustFile
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &tf)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !slices.Contains(tf.TrustedWorkspaces, abs) {
		tf.TrustedWorkspaces = append(tf.TrustedWorkspaces, abs)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(tf)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
