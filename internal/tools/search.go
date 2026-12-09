package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/zhimoe/aglet/internal/textutil"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
)

const (
	maxGrepMatches = 200
	maxGrepFile    = 2 * 1024 * 1024
	maxGrepBytes   = 1024 * 1024
)

type grepArgs struct {
	Pattern    string `json:"pattern" jsonschema:"Regular expression to search for."`
	Path       string `json:"path,omitempty" jsonschema:"File or directory relative to the workspace. Default '.'."`
	Glob       string `json:"glob,omitempty" jsonschema:"Optional doublestar glob filter, e.g. '**/*.go'."`
	IgnoreCase bool   `json:"ignore_case,omitempty" jsonschema:"Case-insensitive matching."`
}

type grepResult struct {
	Matches   string `json:"matches"`
	Count     int    `json:"count"`
	Truncated bool   `json:"truncated"`
	Skipped   int    `json:"skipped,omitzero"`
}

func newGrepTool(deps Deps) (tool.Tool, error) {
	handler := func(ctx adkagent.Context, args grepArgs) (grepResult, error) {
		if args.Pattern == "" {
			return grepResult{}, fmt.Errorf("pattern is required")
		}
		p := args.Path
		if p == "" {
			p = "."
		}
		summary := fmt.Sprintf("Grep %q in %s", args.Pattern, p)
		if err := authorize(ctx, deps, "grep", summary, map[string]any{
			"pattern": args.Pattern, "path": p, "glob": args.Glob, "ignore_case": args.IgnoreCase,
		}); err != nil {
			return grepResult{}, err
		}
		abs, err := resolvePath(deps.Workspace, p)
		if err != nil {
			return grepResult{}, err
		}
		if out, ok, err := runRipgrep(ctx, deps.Workspace, abs, args); ok {
			return out, err
		}
		return walkGrep(ctx, deps.Workspace, abs, args)
	}
	return functiontool.New(functiontool.Config{
		Name:        "grep",
		Description: "Search file contents with a regular expression. Uses ripgrep when available.",
	}, handler)
}

// grepOutput retains complete match lines until the result limit. If a single
// line would exceed the byte budget, its prefix is returned with a marker.
type grepOutput struct {
	buffer    limitedBuffer
	count     int
	truncated bool
}

func newGrepOutput() *grepOutput {
	return &grepOutput{buffer: limitedBuffer{limit: maxGrepBytes + 1}}
}

func (o *grepOutput) Write(p []byte) (int, error) {
	size := len(p)
	for len(p) > 0 && !o.truncated {
		if o.count >= maxGrepMatches {
			o.truncated = true
			break
		}
		line, rest, found := bytes.Cut(p, []byte{'\n'})
		if found {
			line = p[:len(line)+1]
			o.count++
		}
		_, _ = o.buffer.Write(line)
		o.truncated = o.buffer.truncated
		p = rest
	}
	return size, nil
}

func (o *grepOutput) result() grepResult {
	raw := strings.TrimSuffix(o.buffer.String(), "\n")
	var normalized strings.Builder
	for line := range strings.SplitSeq(raw, "\n") {
		if normalized.Len() > 0 {
			normalized.WriteByte('\n')
		}
		normalized.WriteString(strings.TrimPrefix(line, "./"))
	}
	out, cut := textutil.Bytes(normalized.String(), maxGrepBytes, textutil.Truncation)
	if o.truncated && !cut && o.count < maxGrepMatches {
		out += textutil.Truncation
	}
	count := strings.Count(raw, "\n")
	if raw != "" {
		count++
	}
	return grepResult{Matches: out, Count: count, Truncated: o.truncated || cut}
}

type ripgrepOutput struct {
	*grepOutput
	cancel context.CancelFunc
}

func (o ripgrepOutput) Write(p []byte) (int, error) {
	n, err := o.grepOutput.Write(p)
	if o.truncated {
		o.cancel()
	}
	return n, err
}

func runRipgrep(ctx context.Context, workspace, abs string, args grepArgs) (grepResult, bool, error) {
	rg, err := exec.LookPath("rg")
	if err != nil {
		return grepResult{}, false, nil
	}
	rel, err := filepath.Rel(workspace, abs)
	if err != nil {
		return grepResult{}, true, err
	}
	cmdArgs := []string{"--no-config", "--line-number", "--with-filename", "--no-heading", "--color", "never", "--path-separator", "/", "-e", args.Pattern}
	if args.IgnoreCase {
		cmdArgs = append(cmdArgs, "-i")
	}
	if args.Glob != "" {
		cmdArgs = append(cmdArgs, "--glob", args.Glob)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(runCtx, rg, append(cmdArgs, "--", rel)...)
	cmd.Dir = workspace
	stdout := newGrepOutput()
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stdout = ripgrepOutput{grepOutput: stdout, cancel: cancel}
	cmd.Stderr = stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return grepResult{}, true, ctx.Err()
	}
	if err == nil || stdout.truncated {
		return stdout.result(), true, nil
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return grepResult{}, true, nil
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return grepResult{}, true, fmt.Errorf("ripgrep: %s", msg)
	}
	return grepResult{}, true, fmt.Errorf("ripgrep: %w", err)
}

func walkGrep(ctx context.Context, workspace, abs string, args grepArgs) (grepResult, error) {
	flags := ""
	if args.IgnoreCase {
		flags = "(?i)"
	}
	re, err := regexp.Compile(flags + args.Pattern)
	if err != nil {
		return grepResult{}, fmt.Errorf("invalid pattern: %w", err)
	}
	physical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return grepResult{}, err
	}
	workspaceRoot, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return grepResult{}, err
	}
	root, err := os.OpenRoot(workspaceRoot)
	if err != nil {
		return grepResult{}, err
	}
	defer root.Close()
	out := newGrepOutput()
	skipped := 0
	err = filepath.WalkDir(physical, func(path string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if path == physical {
				return walkErr
			}
			skipped++
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".hg", ".svn", "node_modules", "vendor", ".venv", "__pycache__":
				if path != physical {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() && path != physical {
			return nil
		}
		rel, err := filepath.Rel(physical, path)
		if err != nil {
			return err
		}
		workspaceRel, err := filepath.Rel(workspace, filepath.Join(abs, rel))
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(workspaceRel)
		if args.Glob != "" {
			matchPath := rel
			if matchPath == "." {
				matchPath = filepath.Base(path)
			}
			ok, err := doublestar.Match(args.Glob, filepath.ToSlash(matchPath))
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
		}
		file, err := filepath.Rel(workspaceRoot, path)
		if err != nil {
			return err
		}
		data, err := readRegularFile(root, file, maxGrepFile)
		if err != nil {
			if path == physical {
				return err
			}
			skipped++
			return nil
		}
		if bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		lineNumber := 0
		for line := range strings.SplitSeq(strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), "\n") {
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(data) == 0 {
				break
			}
			lineNumber++
			if re.MatchString(line) {
				fmt.Fprintf(out, "%s:%d:%s\n", relSlash, lineNumber, line)
				if out.truncated {
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil {
		return grepResult{}, err
	}
	result := out.result()
	result.Skipped = skipped
	return result, nil
}
