package coding

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/tools"
)

// RegisterSearch registers glob and grep tools.
func RegisterSearch(reg *tools.Registry, workspace string) {
	reg.Register(&tools.FuncTool{
		ToolName: "glob",
		ToolDesc: "Find files matching a glob pattern (supports **).",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern": map[string]any{"type": "string", "description": "Glob pattern, e.g. **/*.go"},
				"path":    map[string]any{"type": "string", "description": "Base directory (default workspace)"},
			},
			"required": []string{"pattern"},
		},
		Risk:     protocol.RiskRead,
		Parallel: true,
		ExecuteFn: func(_ context.Context, args map[string]any) (string, error) {
			pat, _ := args["pattern"].(string)
			base := resolvePath(workspace, stringArg(args, "path"))
			matches, err := doublestar.Glob(os.DirFS(base), pat)
			if err != nil {
				return "", err
			}
			const maxMatches = 200
			var b strings.Builder
			for i, m := range matches {
				if i >= maxMatches {
					fmt.Fprintf(&b, "... (%d more matches)\n", len(matches)-maxMatches)
					break
				}
				b.WriteString(m + "\n")
			}
			if b.Len() == 0 {
				return "(no matches)", nil
			}
			return b.String(), nil
		},
	})

	reg.Register(&tools.FuncTool{
		ToolName: "grep",
		ToolDesc: "Search file contents with a regular expression (uses ripgrep when available).",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern": map[string]any{"type": "string", "description": "Regex pattern to search for"},
				"path":    map[string]any{"type": "string", "description": "File or directory path (default workspace)"},
			},
			"required": []string{"pattern"},
		},
		Risk:     protocol.RiskRead,
		Parallel: true,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			pat, _ := args["pattern"].(string)
			if pat == "" {
				return "", fmt.Errorf("pattern is required")
			}
			target := resolvePath(workspace, stringArg(args, "path"))
			if rgPath, err := exec.LookPath("rg"); err == nil {
				cmd := exec.CommandContext(ctx, rgPath, "-n", "--max-count", "200", "--max-filesize", "1M", "--", pat, target)
				out, err := cmd.CombinedOutput()
				if err != nil && len(out) == 0 {
					return "(no matches)", nil
				}
				return string(out), nil
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			hits := 0
			_ = filepath.WalkDir(target, func(p string, d fs.DirEntry, err error) error {
				if err != nil || hits >= 200 {
					return nil
				}
				if d.IsDir() {
					name := d.Name()
					if name == ".git" || name == "node_modules" || name == "vendor" {
						return filepath.SkipDir
					}
					return nil
				}
				f, err := os.Open(p)
				if err != nil {
					return nil
				}
				defer f.Close()
				sc := bufio.NewScanner(f)
				lineNo := 0
				for sc.Scan() {
					lineNo++
					line := sc.Text()
					if re.MatchString(line) {
						rel, _ := filepath.Rel(workspace, p)
						fmt.Fprintf(&b, "%s:%d:%s\n", rel, lineNo, line)
						hits++
						if hits >= 200 {
							break
						}
					}
				}
				return nil
			})
			if b.Len() == 0 {
				return "(no matches)", nil
			}
			return b.String(), nil
		},
	})
}

func stringArg(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return s
}
