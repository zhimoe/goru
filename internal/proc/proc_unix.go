//go:build unix

package proc

import (
	"os/exec"
	"syscall"
)

// ConfigureGroup places the child command into its own process group so it can
// be cleanly terminated along with all descendants.
func ConfigureGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// AttachGroup is a no-op on Unix where Setpgid isolates the process group.
func AttachGroup(_ *exec.Cmd) error { return nil }

// ReleaseGroup is a no-op on Unix.
func ReleaseGroup(_ *exec.Cmd) {}

// KillGroup terminates the process and its process group.
func KillGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
