package coding

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/zhimoe/goru/internal/proc"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/sandbox"
	"github.com/zhimoe/goru/internal/tools"
)

// CommandError carries structured status, exit code, and bounded output for failed shell commands.
type CommandError struct {
	Status   string // "exit_error" | "timeout" | "error"
	ExitCode int
	Output   string
	Err      error
}

func (e *CommandError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "command failed (status=%s exit_code=%d): %v", e.Status, e.ExitCode, e.Err)
	if strings.TrimSpace(e.Output) != "" {
		b.WriteByte('\n')
		b.WriteString(e.Output)
	}
	return b.String()
}

func (e *CommandError) Unwrap() error { return e.Err }

type bgJob struct {
	id      string
	cmd     *exec.Cmd
	cancel  context.CancelFunc
	mu      sync.Mutex
	buf     bytes.Buffer
	done    bool
	exitErr error
}

// ShellManager tracks background shell jobs.
type ShellManager struct {
	mu   sync.Mutex
	jobs map[string]*bgJob
}

func NewShellManager() *ShellManager {
	return &ShellManager{jobs: make(map[string]*bgJob)}
}

func (m *ShellManager) CloseAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		j.cancel()
		_ = proc.KillGroup(j.cmd)
	}
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

// RegisterShell registers run_command, bash_output, and kill_shell with OS sandbox support.
func RegisterShell(reg *tools.Registry, workspace string, sb *sandbox.Sandbox, mgr *ShellManager) {
	if mgr == nil {
		mgr = NewShellManager()
	}

	reg.Register(&tools.FuncTool{
		ToolName: "run_command",
		ToolDesc: "Execute a shell command inside the workspace (respecting active OS sandbox). Supports optional timeout_sec and background.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command":     map[string]any{"type": "string", "description": "Shell command to execute"},
				"cwd":         map[string]any{"type": "string", "description": "Working directory (default workspace)"},
				"timeout_sec": map[string]any{"type": "integer", "description": "Timeout in seconds (default 60)"},
				"background":  map[string]any{"type": "boolean", "description": "Run in background and return job_id"},
			},
			"required": []string{"command"},
		},
		Risk:     protocol.RiskExec,
		Parallel: false,
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			command := stringArg(args, "command")
			if strings.TrimSpace(command) == "" {
				return "", fmt.Errorf("command is required")
			}
			cwd := resolvePath(workspace, stringArg(args, "cwd"))
			timeout := time.Duration(intArg(args, "timeout_sec", 60)) * time.Second
			bg, _ := args["background"].(bool)

			shellBin, shellFlag := "sh", "-c"
			if runtime.GOOS == "windows" {
				shellBin, shellFlag = "cmd.exe", "/C"
			}

			if bg {
				bgCtx, cancel := context.WithCancel(context.Background())
				var cmd *exec.Cmd
				var err error
				if sb != nil {
					cmd, err = sb.Command(bgCtx, shellBin, shellFlag, command)
				} else {
					cmd = exec.CommandContext(bgCtx, shellBin, shellFlag, command)
				}
				if err != nil {
					cancel()
					return "", err
				}
				cmd.Dir = cwd
				proc.ConfigureGroup(cmd)
				job := &bgJob{id: uuid.New().String()[:8], cmd: cmd, cancel: cancel}
				w := lockedWriter{mu: &job.mu, buf: &job.buf}
				cmd.Stdout = w
				cmd.Stderr = w
				if err := cmd.Start(); err != nil {
					cancel()
					return "", err
				}
				mgr.mu.Lock()
				mgr.jobs[job.id] = job
				mgr.mu.Unlock()
				go func() {
					err := cmd.Wait()
					job.mu.Lock()
					job.done = true
					job.exitErr = err
					job.mu.Unlock()
				}()
				return fmt.Sprintf("Started background job %s", job.id), nil
			}

			runCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			var cmd *exec.Cmd
			var err error
			if sb != nil {
				cmd, err = sb.Command(runCtx, shellBin, shellFlag, command)
			} else {
				cmd = exec.CommandContext(runCtx, shellBin, shellFlag, command)
			}
			if err != nil {
				return "", err
			}
			cmd.Dir = cwd
			proc.ConfigureGroup(cmd)
			out, err := cmd.CombinedOutput()
			if err != nil {
				cmdErr := &CommandError{
					Status:   "error",
					ExitCode: -1,
					Output:   string(out),
					Err:      err,
				}
				if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
					cmdErr.Status = "timeout"
				} else if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
					cmdErr.Status = "exit_error"
					cmdErr.ExitCode = exitErr.ExitCode()
				}
				return "", cmdErr
			}
			if len(out) == 0 {
				return "(no output)", nil
			}
			return string(out), nil
		},
	})

	reg.Register(&tools.FuncTool{
		ToolName: "bash_output",
		ToolDesc: "Read output and status of a background shell job.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"job_id": map[string]any{"type": "string", "description": "Background job ID"},
			},
			"required": []string{"job_id"},
		},
		Risk:     protocol.RiskRead,
		Parallel: true,
		ExecuteFn: func(_ context.Context, args map[string]any) (string, error) {
			id := stringArg(args, "job_id")
			mgr.mu.Lock()
			job, ok := mgr.jobs[id]
			mgr.mu.Unlock()
			if !ok {
				return "", fmt.Errorf("unknown job_id %q", id)
			}
			job.mu.Lock()
			defer job.mu.Unlock()
			status := "running"
			if job.done {
				if job.exitErr != nil {
					status = fmt.Sprintf("exited (%v)", job.exitErr)
				} else {
					status = "exited (0)"
				}
			}
			return fmt.Sprintf("Job %s [%s]:\n%s", id, status, job.buf.String()), nil
		},
	})

	reg.Register(&tools.FuncTool{
		ToolName: "kill_shell",
		ToolDesc: "Terminate a background shell job.",
		ToolParams: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"job_id": map[string]any{"type": "string", "description": "Background job ID"},
			},
			"required": []string{"job_id"},
		},
		Risk:     protocol.RiskExec,
		Parallel: false,
		ExecuteFn: func(_ context.Context, args map[string]any) (string, error) {
			id := stringArg(args, "job_id")
			mgr.mu.Lock()
			job, ok := mgr.jobs[id]
			mgr.mu.Unlock()
			if !ok {
				return "", fmt.Errorf("unknown job_id %q", id)
			}
			job.cancel()
			_ = proc.KillGroup(job.cmd)
			return fmt.Sprintf("Killed job %s", id), nil
		},
	})
}
