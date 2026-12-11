package headless

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/protocol"
	"golang.org/x/term"
)

// Options configures a headless one-shot run.
type Options struct {
	SessionID    string
	Prompt       string
	Images       []protocol.ImageAttachment
	OutputFormat string // "text" | "json" | "stream-json"
	OutputFile   string
	OutputSchema string
	ShowThoughts bool
	Stdin        io.Reader
	Stdout       io.Writer
	Stderr       io.Writer
}

// Run executes a single turn in headless / pipe mode.
func Run(ctx context.Context, rt *runtime.Runtime, opts Options) (protocol.TurnTrace, error) {
	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	stdin := opts.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	format := cmp.Or(strings.ToLower(opts.OutputFormat), "text")

	var approvalHook protocol.ApprovalHook
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		reader := bufio.NewReader(stdin)
		approvalHook = protocol.ApprovalHookFunc(func(_ context.Context, req protocol.ApprovalRequest) (protocol.ApprovalDecision, error) {
			fmt.Fprintf(stderr, "\n[Approval Required] %s (%s)\n", req.ToolName, req.RiskLevel)
			if req.Diff != "" {
				fmt.Fprintln(stderr, req.Diff)
			} else if len(req.Args) > 0 {
				fmt.Fprintf(stderr, "Args: %s\n", protocol.MarshalJSONString(req.Args))
			}
			fmt.Fprint(stderr, "Allow? [y]es / [a]lways / [n]o: ")
			line, _ := reader.ReadString('\n')
			ans := strings.ToLower(strings.TrimSpace(line))
			switch ans {
			case "y", "yes":
				return protocol.ApprovalDecision{Approved: true}, nil
			case "a", "always":
				return protocol.ApprovalDecision{Approved: true, AlwaysAllow: true}, nil
			default:
				return protocol.ApprovalDecision{Approved: false, Reason: "denied on stdin"}, nil
			}
		})
	}

	var finalText strings.Builder
	emit := func(ev protocol.Event) {
		switch format {
		case "stream-json":
			b, err := json.Marshal(ev)
			if err == nil {
				fmt.Fprintln(stdout, string(b))
			}
		case "text":
			switch ev.Type {
			case protocol.EventThinkingDelta:
				if opts.ShowThoughts {
					if s, ok := ev.Payload["text"].(string); ok {
						fmt.Fprint(stderr, s)
					}
				}
			case protocol.EventTextDelta:
				if s, ok := ev.Payload["text"].(string); ok {
					fmt.Fprint(stdout, s)
					finalText.WriteString(s)
				}
			case protocol.EventToolCallStart:
				fmt.Fprintf(stderr, "\n[tool] %v\n", ev.Payload["tool_name"])
			case protocol.EventError:
				fmt.Fprintf(stderr, "\n[error] %v\n", ev.Payload["error"])
			}
		default: // "json"
			if ev.Type == protocol.EventTextDelta {
				if s, ok := ev.Payload["text"].(string); ok {
					finalText.WriteString(s)
				}
			}
		}
	}

	trace, err := rt.RunTurn(ctx, engine.TurnInput{
		SessionID:    opts.SessionID,
		Prompt:       opts.Prompt,
		Images:       opts.Images,
		ApprovalHook: approvalHook,
	}, emit)

	if format == "text" && finalText.Len() > 0 && !strings.HasSuffix(finalText.String(), "\n") {
		fmt.Fprintln(stdout)
	}

	if opts.OutputSchema != "" && err == nil {
		var parsed any
		if jErr := json.Unmarshal([]byte(strings.TrimSpace(finalText.String())), &parsed); jErr != nil {
			return trace, fmt.Errorf("output failed JSON schema validation: %w", jErr)
		}
	}

	if format == "json" {
		payload := map[string]any{
			"session_id": trace.SessionID,
			"turn_id":    trace.TurnID,
			"output":     finalText.String(),
			"trace":      trace,
		}
		if err != nil {
			payload["error"] = err.Error()
		}
		b, _ := json.Marshal(payload)
		fmt.Fprintln(stdout, string(b))
	}

	if opts.OutputFile != "" && err == nil {
		if wErr := atomicWriteFile(opts.OutputFile, []byte(finalText.String())); wErr != nil {
			return trace, wErr
		}
	}
	return trace, err
}

func atomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".goru-out-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, path)
}
