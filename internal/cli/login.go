package cli

import (
	"bufio"
	"cmp"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/zhimoe/mote/internal/config"
	"golang.org/x/term"
)

func runLogin(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(stderr)
	providerFlag := fs.String("provider", "", "Provider: deepseek | openai | anthropic | any custom name")
	apiKeyFlag := fs.String("api-key", "", "API key")
	modelFlag := fs.String("model", "", "Default model override")
	baseURLFlag := fs.String("base-url", "", "Custom base URL override")
	thinkingFlag := fs.String("thinking", "", "Reasoning level: off | low | medium | high | max")
	if err := fs.Parse(args); err != nil {
		return err
	}

	reader := bufio.NewReader(stdin)
	interactive := stdinIsTerminal(stdin)
	chosen := strings.ToLower(strings.TrimSpace(*providerFlag))
	if chosen == "" {
		fmt.Fprintln(stdout, "Select LLM provider:")
		for i, p := range config.BuiltinProviders {
			fmt.Fprintf(stdout, "  %d) %-10s (%s — default model: %s)\n", i+1, p.DisplayName, p.ID, p.DefaultModel)
		}
		fmt.Fprintf(stdout, "  %d) %-10s (OpenAI-compatible endpoint)\n", len(config.BuiltinProviders)+1, "Other")
		fmt.Fprintf(stdout, "Choice [1-%d] (default 1): ", len(config.BuiltinProviders)+1)
		line := readLine(reader)
		if line == "" {
			line = "1"
		}
		if idx, err := strconv.Atoi(line); err == nil && idx >= 1 && idx <= len(config.BuiltinProviders)+1 {
			if idx == len(config.BuiltinProviders)+1 {
				chosen = "other"
			} else {
				chosen = string(config.BuiltinProviders[idx-1].ID)
			}
		} else {
			chosen = strings.ToLower(line)
		}
	}

	spec := config.LoginSpec{
		Provider:        chosen,
		Model:           strings.TrimSpace(*modelFlag),
		BaseURL:         strings.TrimSpace(*baseURLFlag),
		APIKey:          strings.TrimSpace(*apiKeyFlag),
		ReasoningEffort: strings.TrimSpace(*thinkingFlag),
	}
	info, builtin := config.ProviderInfo(config.ProviderType(chosen))
	if chosen == "other" {
		builtin = false
	}

	if !builtin {
		if spec.Provider == "other" {
			fmt.Fprint(stdout, "Provider name (e.g. moonshot, ollama): ")
			spec.Provider = readLine(reader)
		}
		spec.Kind = config.ProviderType(spec.Provider)
		if spec.BaseURL == "" {
			fmt.Fprint(stdout, "Base URL (e.g. https://api.example.com/v1): ")
			spec.BaseURL = readLine(reader)
		}
		if spec.Model == "" {
			fmt.Fprint(stdout, "Model ID: ")
			spec.Model = readLine(reader)
		}
	} else {
		spec.Kind = info.ID
		spec.BaseURL = cmp.Or(spec.BaseURL, info.DefaultURL)
	}

	if spec.APIKey == "" {
		var label string
		if builtin {
			label = fmt.Sprintf("%s API key (leave blank to keep env %s)", info.DisplayName, info.EnvVar)
		} else {
			label = "API key (leave blank for a keyless local endpoint)"
		}
		fmt.Fprintf(stdout, "Enter %s: ", label)
		if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			raw, err := term.ReadPassword(int(f.Fd()))
			fmt.Fprintln(stdout)
			if err != nil {
				return err
			}
			spec.APIKey = strings.TrimSpace(string(raw))
		} else {
			spec.APIKey = readLine(reader)
		}
	}

	if spec.Model == "" && builtin {
		if interactive {
			fmt.Fprintf(stdout, "Default model [%s] (available: %s): ", info.DefaultModel, strings.Join(info.Models, ", "))
			spec.Model = cmp.Or(readLine(reader), info.DefaultModel)
		} else {
			spec.Model = info.DefaultModel
		}
	}
	if spec.Model == "" {
		return fmt.Errorf("model id is required")
	}

	levels := config.ThinkingLevelsFor(spec.Kind, spec.Model)
	if len(levels) > 0 {
		current := config.NormalizeThinkingLevel(spec.ReasoningEffort)
		defaultLevel := "high"
		if slices.Contains(levels, "medium") {
			defaultLevel = "medium"
		} else if !slices.Contains(levels, defaultLevel) {
			defaultLevel = levels[0]
		}
		if current != "" && !slices.Contains(levels, current) {
			return fmt.Errorf("thinking level %q is not supported by %s (valid: %s)", current, spec.Model, strings.Join(levels, ", "))
		}
		if interactive {
			fmt.Fprintf(stdout, "Thinking level [%s] (%s): ", cmp.Or(current, defaultLevel), strings.Join(levels, ", "))
			spec.ReasoningEffort = cmp.Or(readLine(reader), current, defaultLevel)
		} else {
			spec.ReasoningEffort = cmp.Or(current, defaultLevel)
		}
	} else {
		spec.ReasoningEffort = ""
	}

	saved, err := config.SaveProviderLogin(spec)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "✓ Saved %s credentials to %s (0600)\n", spec.Provider, config.CredentialsPath())
	fmt.Fprintf(stdout, "  Active provider: %s | Model: %s", spec.Provider, saved.Model)
	if saved.ReasoningEffort != "" {
		fmt.Fprintf(stdout, " | Thinking: %s", saved.ReasoningEffort)
	}
	fmt.Fprintln(stdout)
	return nil
}

func readLine(reader *bufio.Reader) string {
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(line)
}

func stdinIsTerminal(stdin io.Reader) bool {
	f, ok := stdin.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}
