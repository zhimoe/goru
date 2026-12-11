//go:build !unix

package proc

import "os/exec"

// ConfigureGroup configures child process termination on non-Unix platforms.
func ConfigureGroup(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
}

// KillGroup terminates the process.
func KillGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
