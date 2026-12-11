package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/zhimoe/goru/internal/config"
)

// Status describes sandbox availability on the current host.
type Status struct {
	OS        string `json:"os"`
	Backend   string `json:"backend"` // "seatbelt" | "bwrap" | "none"
	Available bool   `json:"available"`
	Mode      string `json:"mode"`
}

// Sandbox wraps child processes in an OS-level sandbox (macOS Seatbelt or Linux bwrap).
type Sandbox struct {
	Cfg       config.SandboxConfig
	Workspace string
	detectFn  func() Status // optional override for testing
}

func New(workspace string, cfg config.SandboxConfig) *Sandbox {
	abs, _ := filepath.Abs(workspace)
	return &Sandbox{Cfg: cfg, Workspace: abs}
}

// Detect returns the host sandbox backend availability.
func (s *Sandbox) Detect() Status {
	if s.detectFn != nil {
		return s.detectFn()
	}
	st := Status{OS: runtime.GOOS, Mode: s.Cfg.Mode, Backend: "none"}
	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("sandbox-exec"); err == nil {
			st.Backend = "seatbelt"
			st.Available = true
		}
	case "linux":
		if _, err := exec.LookPath("bwrap"); err == nil {
			st.Backend = "bwrap"
			st.Available = true
		}
	}
	return st
}

// Command builds an *exec.Cmd wrapped in the configured OS sandbox (if enabled).
func (s *Sandbox) Command(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
	mode := strings.TrimSpace(s.Cfg.Mode)
	if mode == "" || mode == "off" {
		if s.Cfg.NoNetwork {
			return nil, fmt.Errorf("network isolation requested (no_network=true) but sandbox mode is off")
		}
		return exec.CommandContext(ctx, name, args...), nil
	}

	st := s.Detect()
	if !st.Available {
		if s.Cfg.NoNetwork {
			return nil, fmt.Errorf("network isolation requested (no_network=true) but no OS sandbox backend is available on %s", runtime.GOOS)
		}
		if s.Cfg.Require {
			return nil, fmt.Errorf("sandbox required (mode=%s) but no OS sandbox backend available on %s", mode, runtime.GOOS)
		}
		return exec.CommandContext(ctx, name, args...), nil
	}

	switch st.Backend {
	case "seatbelt":
		profile := s.buildSeatbeltProfile(mode)
		sbArgs := append([]string{"-p", profile, name}, args...)
		return exec.CommandContext(ctx, "sandbox-exec", sbArgs...), nil
	case "bwrap":
		bwrapArgs := s.buildBwrapArgs(mode, name, args)
		return exec.CommandContext(ctx, "bwrap", bwrapArgs...), nil
	default:
		return exec.CommandContext(ctx, name, args...), nil
	}
}

func (s *Sandbox) buildSeatbeltProfile(mode string) string {
	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(allow default)\n")
	// Deny reading sensitive credential directories.
	home, _ := os.UserHomeDir()
	if home != "" {
		for _, secretDir := range []string{".ssh", ".aws", ".gnupg", ".config/goru/credentials.json"} {
			p := filepath.Join(home, secretDir)
			fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", p)
			fmt.Fprintf(&b, "(deny file-write* (subpath %q))\n", p)
		}
	}
	// Restrict writes to allowed roots only.
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(allow file-write* (literal \"/dev/null\") (literal \"/dev/tty\") (subpath \"/private/tmp\") (subpath \"/tmp\"))\n")
	if tmp := os.TempDir(); tmp != "" {
		if realTmp, err := filepath.EvalSymlinks(tmp); err == nil {
			fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realTmp)
		}
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", tmp)
	}
	if mode == "workspace-write" {
		if s.Workspace != "" {
			fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", s.Workspace)
			if realWS, err := filepath.EvalSymlinks(s.Workspace); err == nil && realWS != s.Workspace {
				fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realWS)
			}
		}
		for _, root := range s.Cfg.WriteRoots {
			r := config.ExpandHome(root)
			if abs, err := filepath.Abs(r); err == nil {
				fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", abs)
			}
		}
	}
	if s.Cfg.NoNetwork {
		b.WriteString("(deny network*)\n")
	}
	return b.String()
}

func (s *Sandbox) buildBwrapArgs(mode, name string, args []string) []string {
	out := []string{
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--die-with-parent",
	}
	if mode == "workspace-write" && s.Workspace != "" {
		out = append(out, "--bind", s.Workspace, s.Workspace)
	}
	for _, root := range s.Cfg.WriteRoots {
		r := config.ExpandHome(root)
		if abs, err := filepath.Abs(r); err == nil && mode == "workspace-write" {
			out = append(out, "--bind", abs, abs)
		}
	}
	if s.Cfg.NoNetwork {
		out = append(out, "--unshare-net")
	}
	out = append(out, "--", name)
	out = append(out, args...)
	return out
}
