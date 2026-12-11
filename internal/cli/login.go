package cli

import (
	"bufio"
	"cmp"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/zhimoe/goru/internal/config"
	"golang.org/x/term"
)

func runLogin(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(stderr)
	providerFlag := fs.String("provider", "", "Provider ID: deepseek | openai | anthropic")
	apiKeyFlag := fs.String("api-key", "", "API key")
	modelFlag := fs.String("model", "", "Default model override")
	baseURLFlag := fs.String("base-url", "", "Custom base URL override")
	if err := fs.Parse(args); err != nil {
		return err
	}

	reader := bufio.NewReader(stdin)
	chosen := strings.ToLower(strings.TrimSpace(*providerFlag))
	if chosen == "" {
		fmt.Fprintln(stdout, "Select LLM provider:")
		for i, p := range config.BuiltinProviders {
			fmt.Fprintf(stdout, "  %d) %-10s (%s — default model: %s)\n", i+1, p.DisplayName, p.ID, p.DefaultModel)
		}
		fmt.Fprint(stdout, "Choice [1-3] (default 1): ")
		line, _ := reader.ReadString('\n')
		line = strings.TrimSpace(line)
		if line == "" {
			line = "1"
		}
		if idx, err := strconv.Atoi(line); err == nil && idx >= 1 && idx <= len(config.BuiltinProviders) {
			chosen = string(config.BuiltinProviders[idx-1].ID)
		} else {
			chosen = strings.ToLower(line)
		}
	}

	info, ok := config.ProviderInfo(config.ProviderType(chosen))
	if !ok {
		return fmt.Errorf("unsupported provider %q (supported: deepseek, openai, anthropic)", chosen)
	}

	apiKey := strings.TrimSpace(*apiKeyFlag)
	if apiKey == "" {
		fmt.Fprintf(stdout, "Enter %s API key (or leave blank to keep env %s): ", info.DisplayName, info.EnvVar)
		if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			raw, err := term.ReadPassword(int(f.Fd()))
			fmt.Fprintln(stdout)
			if err != nil {
				return err
			}
			apiKey = strings.TrimSpace(string(raw))
		} else {
			line, _ := reader.ReadString('\n')
			apiKey = strings.TrimSpace(line)
		}
	}
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv(info.EnvVar))
	}
	if apiKey == "" {
		return fmt.Errorf("API key is required for %s", info.DisplayName)
	}

	model := strings.TrimSpace(*modelFlag)
	if model == "" && *providerFlag == "" {
		fmt.Fprintf(stdout, "Default model [%s] (available: %s): ", info.DefaultModel, strings.Join(info.Models, ", "))
		line, _ := reader.ReadString('\n')
		model = cmp.Or(strings.TrimSpace(line), info.DefaultModel)
	}
	model = cmp.Or(model, info.DefaultModel)

	baseURL := cmp.Or(strings.TrimSpace(*baseURLFlag), info.DefaultURL)

	creds, err := config.LoadCredentials()
	if err != nil {
		return err
	}
	creds.DefaultProvider = info.ID
	creds.Providers[string(info.ID)] = config.ProviderCredential{
		APIKey:  apiKey,
		BaseURL: baseURL,
		Model:   model,
	}
	if err := config.SaveCredentials(creds); err != nil {
		return err
	}

	fmt.Fprintf(stdout, "✓ Saved %s credentials to %s (0600)\n", info.DisplayName, config.CredentialsPath())
	fmt.Fprintf(stdout, "  Active provider: %s | Model: %s\n", info.ID, model)
	return nil
}
