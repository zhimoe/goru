package config

import "testing"

func TestRemoveProviderLogin(t *testing.T) {
	t.Setenv("GORU_CONFIG_DIR", t.TempDir())
	if err := SaveCredentials(&Credentials{
		DefaultProvider: ProviderDeepSeek,
		Providers: map[string]ProviderCredential{
			"deepseek": {APIKey: "sk-deep"},
			"openai":   {APIKey: "sk-openai"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	removed, err := RemoveProviderLogin("deepseek")
	if err != nil || !removed {
		t.Fatalf("remove = %v, %v", removed, err)
	}
	creds, err := LoadCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := creds.Providers["deepseek"]; ok {
		t.Fatal("deepseek credential still present")
	}
	if creds.DefaultProvider != ProviderOpenAI {
		t.Fatalf("default provider = %q, want openai", creds.DefaultProvider)
	}
	if removed, err := RemoveProviderLogin("missing"); err != nil || removed {
		t.Fatalf("missing remove = %v, %v", removed, err)
	}
}
