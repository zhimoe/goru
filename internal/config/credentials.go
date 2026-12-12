package config

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ProviderCredential holds API key and optional overrides saved by `goru login`.
type ProviderCredential struct {
	APIKey          string `json:"api_key"`
	BaseURL         string `json:"base_url,omitempty"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// RequiresAPIKey is false for local OpenAI-compatible endpoints that do not
	// authenticate. Nil keeps the built-in default (a key is required).
	RequiresAPIKey *bool `json:"requires_api_key,omitempty"`
}

// Credentials is persisted at ~/.config/goru/credentials.json with 0600 permissions.
type Credentials struct {
	DefaultProvider ProviderType                  `json:"default_provider,omitempty"`
	Providers       map[string]ProviderCredential `json:"providers"`
}

// CredentialsPath returns the path to the credentials file.
func CredentialsPath() string {
	return filepath.Join(ConfigDir(), "credentials.json")
}

// LoadCredentials reads credentials.json if present, or returns an empty Credentials object.
func LoadCredentials() (*Credentials, error) {
	creds := &Credentials{Providers: make(map[string]ProviderCredential)}
	data, err := os.ReadFile(CredentialsPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return creds, nil
		}
		return nil, fmt.Errorf("read credentials: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return creds, nil
	}
	if err := json.Unmarshal(data, creds); err != nil {
		return nil, fmt.Errorf("parse credentials: %w", err)
	}
	if creds.Providers == nil {
		creds.Providers = make(map[string]ProviderCredential)
	}
	return creds, nil
}

// SaveCredentials atomically writes credentials.json with 0600 permissions.
func SaveCredentials(creds *Credentials) error {
	path := CredentialsPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	data, err := json.Marshal(creds)
	if err != nil {
		return fmt.Errorf("marshal credentials: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".credentials-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp credentials: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename credentials: %w", err)
	}
	cleanup = false
	return nil
}

// RemoveProviderLogin deletes a stored provider credential. If it was the
// default provider, another usable provider is selected when possible.
func RemoveProviderLogin(provider string) (bool, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return false, fmt.Errorf("provider name is required")
	}
	creds, err := LoadCredentials()
	if err != nil {
		return false, err
	}
	if _, ok := creds.Providers[provider]; !ok {
		return false, nil
	}
	delete(creds.Providers, provider)
	if string(creds.DefaultProvider) == provider {
		creds.DefaultProvider = ""
		names := make([]string, 0, len(creds.Providers))
		for name := range creds.Providers {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			entry := creds.Providers[name]
			if entry.APIKey != "" || (entry.RequiresAPIKey != nil && !*entry.RequiresAPIKey) {
				creds.DefaultProvider = ProviderType(name)
				break
			}
		}
	}
	if err := SaveCredentials(creds); err != nil {
		return false, err
	}
	return true, nil
}

// AllSecretValues returns all stored API keys so the redactor can scrub them.
func (c *Credentials) AllSecretValues() []string {
	if c == nil {
		return nil
	}
	out := make([]string, 0, len(c.Providers))
	for _, p := range c.Providers {
		if k := strings.TrimSpace(p.APIKey); len(k) >= 8 {
			out = append(out, k)
		}
	}
	return out
}
