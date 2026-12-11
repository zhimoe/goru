package skills

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/tools"
	"gopkg.in/yaml.v3"
)

// Skill represents an Agent Skill loaded from a SKILL.md directory.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Body        string `json:"-"`
}

type frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// Manager discovers and loads Agent Skills (SKILL.md).
type Manager struct {
	skills map[string]Skill
}

func Discover(workspace string, extraDirs []string) *Manager {
	m := &Manager{skills: make(map[string]Skill)}
	home, _ := os.UserHomeDir()
	dirs := []string{
		filepath.Join(config.ConfigDir(), "skills"),
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".agents", "skills"))
	}
	if workspace != "" {
		dirs = append(dirs,
			filepath.Join(workspace, ".agents", "skills"),
			filepath.Join(workspace, ".goru", "skills"),
		)
	}
	for _, d := range extraDirs {
		dirs = append(dirs, config.ExpandHome(d))
	}

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			skillFile := filepath.Join(dir, e.Name(), "SKILL.md")
			data, err := os.ReadFile(skillFile)
			if err != nil {
				continue
			}
			fm, body := parseFrontmatter(string(data))
			name := cmp.Or(strings.TrimSpace(fm.Name), e.Name())
			m.skills[name] = Skill{
				Name:        name,
				Description: strings.TrimSpace(fm.Description),
				Path:        skillFile,
				Body:        strings.TrimSpace(body),
			}
		}
	}
	return m
}

func (m *Manager) List() []Skill {
	out := make([]Skill, 0, len(m.skills))
	for _, s := range m.skills {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Skill) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func (m *Manager) Get(name string) (Skill, bool) {
	s, ok := m.skills[name]
	return s, ok
}

// PromptSummary formats a compact catalog of available skills for the system prompt.
func (m *Manager) PromptSummary() string {
	list := m.List()
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Available Skills (call `load_skill` to read full instructions)\n")
	for _, s := range list {
		fmt.Fprintf(&b, "- **%s**: %s\n", s.Name, cmp.Or(s.Description, "(no description)"))
	}
	return b.String()
}

// RegisterTool registers the `load_skill` tool in the tool registry.
func (m *Manager) RegisterTool(reg *tools.Registry) {
	reg.Register(&tools.FuncTool{
		ToolName: "load_skill",
		ToolDesc: "Load the full SKILL.md instructions for an available skill by name.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Skill name"},
			},
			"required": []string{"name"},
		},
		Risk:     protocol.RiskRead,
		Parallel: true,
		ExecuteFn: func(_ context.Context, args map[string]any) (string, error) {
			name, _ := args["name"].(string)
			s, ok := m.Get(strings.TrimSpace(name))
			if !ok {
				return "", fmt.Errorf("skill %q not found", name)
			}
			return fmt.Sprintf("# Skill: %s\nPath: %s\n\n%s", s.Name, s.Path, s.Body), nil
		},
	})
}

func parseFrontmatter(content string) (frontmatter, string) {
	var fm frontmatter
	trimmed := strings.TrimPrefix(content, "\ufeff")
	if !strings.HasPrefix(trimmed, "---\n") && !strings.HasPrefix(trimmed, "---\r\n") {
		return fm, content
	}
	rest := trimmed[4:]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return fm, content
	}
	_ = yaml.Unmarshal([]byte(rest[:idx]), &fm)
	body := rest[idx+4:]
	body = strings.TrimPrefix(body, "\r")
	body = strings.TrimPrefix(body, "\n")
	return fm, body
}
