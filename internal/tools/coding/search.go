package coding

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/dlclark/regexp2"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/tools"
	"github.com/zhimoe/goru/internal/workspace"
)

const maxGrepFileBytes = 16 << 20

func compileSearchMatcher(pat string) (func([]byte) bool, error) {
	if re, err := regexp.Compile(pat); err == nil {
		return re.Match, nil
	} else if re2, err2 := regexp2.Compile(pat, regexp2.None); err2 == nil {
		re2.MatchTimeout = 200 * time.Millisecond
		return func(line []byte) bool {
			matched, _ := re2.MatchString(string(line))
			return matched
		}, nil
	} else {
		return nil, err
	}
}

// RegisterSearch registers glob and grep tools.
func RegisterSearch(reg *tools.Registry, ws string) {
	reg.MustRegister(&tools.FuncTool{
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
			pat := strings.ReplaceAll(stringArg(args, "pattern"), "\\", "/")
			base, err := workspace.Relative(ws, stringArg(args, "path"))
			if err != nil {
				return "", err
			}
			root, err := os.OpenRoot(ws)
			if err != nil {
				return "", err
			}
			defer closeRoot(root)
			sub, err := root.OpenRoot(base)
			if err != nil {
				return "", err
			}
			defer closeRoot(sub)
			var b strings.Builder
			matches := 0
			err = doublestar.GlobWalk(sub.FS(), pat, func(m string, _ fs.DirEntry) error {
				if matches >= 200 {
					b.WriteString("... (truncated)\n")
					return fs.SkipAll
				}
				b.WriteString(m + "\n")
				matches++
				return nil
			}, doublestar.WithNoFollow(), doublestar.WithFailOnIOErrors())
			if err != nil && err != fs.SkipAll {
				return "", err
			}
			if b.Len() == 0 {
				return "(no matches)", nil
			}
			return b.String(), nil
		},
	})

	reg.MustRegister(&tools.FuncTool{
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
			target, err := workspace.Relative(ws, stringArg(args, "path"))
			if err != nil {
				return "", err
			}
			root, err := os.OpenRoot(ws)
			if err != nil {
				return "", err
			}
			defer closeRoot(root)
			matchLine, err := compileSearchMatcher(pat)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			hits := 0
			explicitFile := false
			visit := func(path string) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				info, err := root.Lstat(path)
				if err != nil {
					return err
				}
				if !info.Mode().IsRegular() {
					return nil
				}
				if info.Size() > maxGrepFileBytes {
					if explicitFile {
						return fmt.Errorf("%s exceeds grep size limit (%d bytes > %d)", path, info.Size(), maxGrepFileBytes)
					}
					return nil
				}
				f, err := root.Open(path)
				if err != nil {
					return err
				}
				defer f.Close()
				var probe [4096]byte
				n, readErr := f.Read(probe[:])
				if readErr != nil && readErr != io.EOF {
					return readErr
				}
				if bytes.IndexByte(probe[:n], 0) >= 0 {
					return nil
				}
				sc := bufio.NewScanner(io.MultiReader(bytes.NewReader(probe[:n]), f))
				sc.Buffer(nil, (2<<20)+1)
				for line := 1; sc.Scan(); line++ {
					if matchLine(sc.Bytes()) {
						fmt.Fprintf(&b, "%s:%d:%s\n", path, line, strings.ToValidUTF8(sc.Text(), "\uFFFD"))
						hits++
						if hits >= 200 || b.Len() >= 1<<20 {
							return fs.SkipAll
						}
					}
				}
				return sc.Err()
			}
			info, err := root.Stat(target)
			if err != nil {
				return "", err
			}
			if !info.IsDir() {
				explicitFile = true
				err = visit(target)
			} else {
				err = walkSearch(ctx, root, target, visit)
			}
			if err != nil && err != fs.SkipAll {
				return "", err
			}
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

// Let ripgrep apply repository ignore rules, but never let an external process
// open a user-selected filename for reading. Content always goes through Root.
func walkSearch(ctx context.Context, root *os.Root, target string, visit func(string) error) error {
	if rg, err := exec.LookPath("rg"); err == nil && target == "." {
		cmd := exec.CommandContext(ctx, rg, "--no-config", "--files", "--null")
		cmd.Dir = root.Name()
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		reader := bufio.NewReader(out)
		var scanErr error
		for {
			name, err := reader.ReadString(0)
			if err == io.EOF {
				break
			}
			if err != nil {
				scanErr = err
				break
			}
			if scanErr = visit(strings.TrimSuffix(name, "\x00")); scanErr != nil {
				break
			}
		}
		if scanErr != nil {
			_ = cmd.Process.Kill()
		}
		err = cmd.Wait()
		if scanErr != nil {
			return scanErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
			return nil
		}
		return err
	}
	return fs.WalkDir(root.FS(), filepath.ToSlash(target), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor":
				return fs.SkipDir
			}
			return nil
		}
		return visit(filepath.FromSlash(p))
	})
}
