//go:build unix

package coding

import (
	"io"
	"os/exec"
	"time"

	"github.com/creack/pty"
)

func startTerminal(cmd *exec.Cmd, output io.Writer) (io.WriteCloser, func(), error) {
	// A controlling terminal requires a new session, which creates its own group.
	cmd.SysProcAttr.Setpgid = false
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 32, Cols: 120})
	if err != nil {
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() { defer close(done); _, _ = io.Copy(output, master) }()
	return master, func() {
		select {
		case <-done:
		case <-time.After(time.Second):
		}
		master.Close()
	}, nil
}
