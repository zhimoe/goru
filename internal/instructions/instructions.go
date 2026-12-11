package instructions

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zhimoe/goru/internal/config"
	"gopkg.in/yaml.v3"
)

// CustomCommand is a Markdown-defined slash command (.goru/commands/*.md).
type CustomCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Prompt      string `json:"-"`
	Path        string `json:"path"`
}

// Expand substitutes $ARGUMENTS and $1..$9 in the command prompt template.
func (c CustomCommand) Expand(rawArgs string) string {
	out := strings.ReplaceAll(c.Prompt, "$ARGUMENTS", rawArgs)
	fields := strings.Fields(rawArgs)
	for i := range 9 {
		val := ""
		if i < len(fields) {
			val = fields[i]
		}
		out = strings.ReplaceAll(out, fmt.Sprintf("$%d", i+1), val)
	}
	return out
}

// SubagentProfile defines a named subagent role and its tool/permission constraints.
type SubagentProfile struct {
	Name         string   `yaml:"name" json:"name"`
	Description  string   `yaml:"description" json:"description"`
	SystemPrompt string   `yaml:"-" json:"-"`
	ReadOnly     bool     `yaml:"read_only" json:"read_only"`
	AllowedTools []string `yaml:"allowed_tools" json:"allowed_tools,omitempty"`
}

// LoadProjectInstructions reads GORU.md, AGENTS.md, AGENTS.override.md, and CLAUDE.md up to 32KB.
func LoadProjectInstructions(workspace string) string {
	if workspace == "" {
		return ""
	}
	candidates := []string{"GORU.md", "AGENTS.md", "AGENTS.override.md", "CLAUDE.md"}
	var b strings.Builder
	const maxBytes = 32 * 1024
	for _, name := range candidates {
		p := filepath.Join(workspace, name)
		data, err := os.ReadFile(p)
		if err != nil || len(data) == 0 {
			continue
		}
		if b.Len()+len(data) > maxBytes {
			remain := maxBytes - b.Len()
			if remain > 0 {
				fmt.Fprintf(&b, "\n## %s (truncated)\n%s\n", name, string(data[:remain]))
			}
			break
		}
		fmt.Fprintf(&b, "\n## %s\n%s\n", name, strings.TrimSpace(string(data)))
	}
	return strings.TrimSpace(b.String())
}

// LoadCustomCommands discovers Markdown commands from ~/.config/goru/commands and (when trusted) .goru/commands.
func LoadCustomCommands(workspace string, trusted bool) map[string]CustomCommand {
	out := make(map[string]CustomCommand)
	dirs := []string{filepath.Join(config.ConfigDir(), "commands")}
	if trusted && workspace != "" {
		dirs = append(dirs, filepath.Join(workspace, ".goru", "commands"))
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			var fm struct {
				Name        string `yaml:"name"`
				Description string `yaml:"description"`
			}
			body := splitFM(string(data), &fm)
			name := cmp.Or(strings.TrimSpace(fm.Name), strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
			out[name] = CustomCommand{
				Name:        name,
				Description: cmp.Or(strings.TrimSpace(fm.Description), "Custom command"),
				Prompt:      strings.TrimSpace(body),
				Path:        p,
			}
		}
	}
	return out
}

// LoadSubagentProfiles returns built-in profiles merged with ~/.config/goru/agents/*.md
// and (when trusted) .goru/agents/*.md. Built-in read-only profiles cannot be downgraded to writable.
func LoadSubagentProfiles(workspace string, trusted bool) map[string]SubagentProfile {
	profiles := map[string]SubagentProfile{
		"general": {
			Name:         "general",
			Description:  "General-purpose coding and research subagent",
			SystemPrompt: "You are a focused subagent. Complete the delegated task thoroughly and return a concise, factual summary.",
			ReadOnly:     false,
		},
		"explore": {
			Name:         "explore",
			Description:  "Read-only codebase exploration and search subagent",
			SystemPrompt: "You are a read-only exploration subagent. Inspect files, search patterns, and report exact findings with file paths and line numbers.",
			ReadOnly:     true,
		},
		"reviewer": {
			Name:         "reviewer",
			Description:  "Read-only code & security review subagent",
			SystemPrompt: "You are a strict code and security reviewer. Inspect diffs and files and report concrete bugs, security risks, and missing tests.",
			ReadOnly:     true,
		},
	}

	dirs := []string{filepath.Join(config.ConfigDir(), "agents")}
	if trusted && workspace != "" {
		dirs = append(dirs, filepath.Join(workspace, ".goru", "agents"))
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			var prof SubagentProfile
			body := splitFM(string(data), &prof)
			prof.Name = cmp.Or(strings.TrimSpace(prof.Name), strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
			prof.SystemPrompt = strings.TrimSpace(body)
			if orig, exists := profiles[prof.Name]; exists && orig.ReadOnly {
				prof.ReadOnly = true
			}
			profiles[prof.Name] = prof
		}
	}
	return profiles
}

// SortedProfiles returns profiles sorted by name.
func SortedProfiles(m map[string]SubagentProfile) []SubagentProfile {
	out := make([]SubagentProfile, 0, len(m))
	for _, p := range m {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b SubagentProfile) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func splitFM(content string, target any) string {
	trimmed := strings.TrimPrefix(content, "\ufeff")
	if !strings.HasPrefix(trimmed, "---\n") && !strings.HasPrefix(trimmed, "---\r\n") {
		return content
	}
	rest := trimmed[4:]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return content
	}
	_ = yaml.Unmarshal([]byte(rest[:idx]), target)
	body := rest[idx+4:]
	body = strings.TrimPrefix(body, "\r")
	body = strings.TrimPrefix(body, "\n")
	return body
}
