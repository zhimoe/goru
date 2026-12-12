package skills

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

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
	Source      string `json:"source"`
	Body        string `json:"-"`
}

const maxSkillTextBytes = 128 * 1024

type frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// Manager discovers and loads Agent Skills (SKILL.md).
type Manager struct {
	skills map[string]Skill
}

func Discover(workspace string, extraDirs []string, trusted bool) *Manager {
	m := &Manager{skills: make(map[string]Skill)}
	home, _ := os.UserHomeDir()
	type location struct {
		path   string
		source string
	}
	dirs := []location{{filepath.Join(config.ConfigDir(), "skills"), "user"}}
	if home != "" {
		dirs = append(dirs, location{filepath.Join(home, ".agents", "skills"), "user"})
	}
	if trusted && workspace != "" {
		dirs = append(dirs,
			location{filepath.Join(workspace, ".agents", "skills"), "workspace"},
			location{filepath.Join(workspace, ".goru", "skills"), "workspace"},
		)
	}
	for _, d := range extraDirs {
		dirs = append(dirs, location{config.ExpandHome(d), "configured"})
	}

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir.path)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			skillDir := filepath.Join(dir.path, e.Name())
			data, err := readSkillText(skillDir, "SKILL.md")
			if err != nil {
				continue
			}
			fm, body := parseFrontmatter(data)
			name := cmp.Or(strings.TrimSpace(fm.Name), e.Name())
			m.skills[name] = Skill{
				Name:        name,
				Description: strings.TrimSpace(fm.Description),
				Path:        filepath.Join(skillDir, "SKILL.md"),
				Source:      dir.source,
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
	for _, t := range m.Tools() {
		reg.Register(t)
	}
}
func (m *Manager) Tools() []*tools.FuncTool {
	var list []*tools.FuncTool
	list = append(list, &tools.FuncTool{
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
			return fmt.Sprintf("# Skill: %s\nPath: %s\nRead bundled text with read_skill_resource using a path relative to this skill directory.\n\n%s", s.Name, s.Path, s.Body), nil
		},
	})
	list = append(list, &tools.FuncTool{
		ToolName: "read_skill_resource",
		ToolDesc: "Read a UTF-8 reference, template, or script as text from a discovered skill package.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Skill name"},
				"path": map[string]any{"type": "string", "description": "Slash-separated path relative to the skill directory"},
			},
			"required": []string{"name", "path"},
		},
		Risk:      protocol.RiskRead,
		Parallel:  true,
		IsTainted: true,
		ExecuteFn: func(_ context.Context, args map[string]any) (string, error) {
			name, _ := args["name"].(string)
			s, ok := m.Get(strings.TrimSpace(name))
			if !ok {
				return "", fmt.Errorf("skill %q not found", name)
			}
			resource, _ := args["path"].(string)
			return readSkillText(filepath.Dir(s.Path), resource)
		},
	})
	return list
}

func readSkillText(dir, resource string) (string, error) {
	path, err := filepath.Localize(resource)
	if err != nil || path == "." {
		return "", fmt.Errorf("expected a resource file path relative to the skill directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("skill resource %q must be a regular file", resource)
	}
	f, err := root.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSkillTextBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxSkillTextBytes {
		return "", fmt.Errorf("skill resource %q exceeds %d bytes", resource, maxSkillTextBytes)
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", fmt.Errorf("skill resource %q must contain UTF-8 text", resource)
	}
	return string(data), nil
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
