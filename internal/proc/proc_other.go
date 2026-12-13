//go:build !unix && !windows

package proc

import "os/exec"

// ConfigureGroup configures child process termination on non-Unix, non-Windows platforms.
func ConfigureGroup(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
}

// AttachGroup is a no-op on platforms without Job Objects.
func AttachGroup(_ *exec.Cmd) error { return nil }

// ReleaseGroup is a no-op on platforms without Job Objects.
func ReleaseGroup(_ *exec.Cmd) {}

// KillGroup terminates the process.
func KillGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
