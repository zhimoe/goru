// Package commands discovers and expands user-defined slash commands.
package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/zhimoe/aglet/internal/config"
	"github.com/zhimoe/aglet/internal/frontmatter"
	"github.com/zhimoe/aglet/internal/textutil"
)

// Command is a Markdown prompt template invoked as /name.
type Command struct {
	Name         string
	Description  string
	ArgumentHint string
	AllowedTools []string
	Model        string
	Path         string
	Body         string
}

type commandFrontmatter struct {
	Description  string     `yaml:"description"`
	ArgumentHint hintString `yaml:"argument-hint"`
	AllowedTools toolList   `yaml:"allowed-tools"`
	Model        string     `yaml:"model"`
}

// hintString accepts both `argument-hint: "[base]"` and the unquoted YAML
// sequence form `argument-hint: [base]` used by Claude commands.
type hintString string

func (h *hintString) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		*h = hintString(node.Value)
		return nil
	case yaml.SequenceNode:
		var parts []string
		if err := node.Decode(&parts); err != nil {
			return err
		}
		*h = hintString("[" + strings.Join(parts, ", ") + "]")
		return nil
	default:
		return fmt.Errorf("argument-hint must be a string or a list")
	}
}

type toolList []string

func (t *toolList) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*t = strings.FieldsFunc(node.Value, func(r rune) bool { return unicode.IsSpace(r) || r == ',' })
		return nil
	}
	return node.Decode((*[]string)(t))
}

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_:-]*$`)

// Discover loads commands from the configured directories. Relative
// directories are resolved against the workspace. Missing directories are
// ignored; malformed files produce warnings.
func Discover(workspace string, dirs []string, maxBytes int) ([]Command, []string, error) {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	abs, err := filepath.Abs(config.ExpandPath(workspace))
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	var warnings []string
	var out []Command
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		root := config.ExpandPath(dir)
		if !filepath.IsAbs(root) {
			root = filepath.Join(abs, root)
		}

		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				if !os.IsNotExist(err) {
					warnings = append(warnings, err.Error())
				}
				return nil
			}
			if d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".md") {
				return nil
			}
			data, err := textutil.ReadDefinition(path, maxBytes)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", path, err))
				return nil
			}
			cmd, err := parse(root, path, data, maxBytes)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", path, err))
				return nil
			}
			if seen[cmd.Name] {
				warnings = append(warnings, fmt.Sprintf("duplicate command %q ignored: %s", cmd.Name, path))
				return nil
			}
			seen[cmd.Name] = true
			out = append(out, cmd)
			return nil
		})
		if err != nil {
			return nil, warnings, err
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, warnings, nil
}

func parse(root, path string, data []byte, maxBytes int) (Command, error) {
	doc, err := frontmatter.Split(data)
	if err != nil {
		return Command{}, err
	}
	var fm commandFrontmatter
	if doc.HasFrontmatter {
		if err := yaml.Unmarshal([]byte(doc.Header), &fm); err != nil {
			return Command{}, fmt.Errorf("frontmatter: %w", err)
		}
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return Command{}, err
	}
	name := strings.TrimSuffix(rel, filepath.Ext(rel))
	name = strings.ReplaceAll(name, string(filepath.Separator), ":")
	name = strings.TrimSpace(name)
	if !namePattern.MatchString(name) {
		return Command{}, fmt.Errorf("invalid command name %q", name)
	}
	body := strings.TrimSpace(doc.Body)
	body = textutil.ClipBytes(body, maxBytes, textutil.Truncation)
	desc := strings.TrimSpace(fm.Description)
	if desc == "" {
		for line := range strings.SplitSeq(body, "\n") {
			line = strings.TrimSpace(strings.TrimLeft(line, "#"))
			if line != "" {
				desc = line
				break
			}
		}
	}
	return Command{
		Name:         name,
		Description:  desc,
		ArgumentHint: strings.TrimSpace(string(fm.ArgumentHint)),
		AllowedTools: []string(fm.AllowedTools),
		Model:        strings.TrimSpace(fm.Model),
		Path:         path,
		Body:         body,
	}, nil
}

// Find returns the command with the exact name.
func Find(list []Command, name string) (Command, bool) {
	for _, c := range list {
		if c.Name == name {
			return c, true
		}
	}
	return Command{}, false
}

// ParseInvocation splits a leading "/name args" invocation.
func ParseInvocation(line string) (name, args string, ok bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "/") {
		return "", "", false
	}
	rest := strings.TrimSpace(line[1:])
	if rest == "" {
		return "", "", false
	}
	if i := strings.IndexFunc(rest, unicode.IsSpace); i >= 0 {
		return rest[:i], strings.TrimSpace(rest[i:]), true
	}
	return rest, "", true
}

// Expand substitutes $ARGUMENTS and $1..$9, then appends args when the body
// has no placeholder. A literal dollar is written as \$.
func Expand(c Command, args string) string {
	args = strings.TrimSpace(args)
	fields := splitArguments(args)
	var body strings.Builder
	replaced := false
	for rest := c.Body; rest != ""; {
		switch {
		case strings.HasPrefix(rest, `\$`):
			body.WriteByte('$')
			rest = rest[2:]
		case strings.HasPrefix(rest, "$ARGUMENTS"):
			body.WriteString(args)
			rest = rest[len("$ARGUMENTS"):]
			replaced = true
		case len(rest) > 1 && rest[0] == '$' && rest[1] >= '1' && rest[1] <= '9':
			if i := int(rest[1] - '1'); i < len(fields) {
				body.WriteString(fields[i])
			}
			rest = rest[2:]
			replaced = true
		default:
			body.WriteByte(rest[0])
			rest = rest[1:]
		}
	}
	if !replaced && args != "" {
		body.WriteString("\n\n")
		body.WriteString(args)
	}
	return body.String()
}

// splitArguments recognizes quotes and escapes in positional arguments.
// Unclosed quotes consume the remaining argument, so prompt text is preserved.
func splitArguments(args string) []string {
	var fields []string
	var field strings.Builder
	var quote rune
	started := false
	for args != "" {
		r, size := utf8.DecodeRuneInString(args)
		args = args[size:]
		switch {
		case r == quote:
			quote = 0
		case r == '\\' && quote != '\'' && args != "":
			next, n := utf8.DecodeRuneInString(args)
			if unicode.IsSpace(next) || next == '\\' || next == '"' || next == '\'' {
				args = args[n:]
				r = next
			}
			field.WriteRune(r)
			started = true
		case quote != 0:
			field.WriteRune(r)
		case r == '"' || r == '\'':
			quote = r
			started = true
		case unicode.IsSpace(r):
			if started {
				fields = append(fields, field.String())
				field.Reset()
				started = false
			}
		default:
			field.WriteRune(r)
			started = true
		}
	}
	if started {
		fields = append(fields, field.String())
	}
	return fields
}
