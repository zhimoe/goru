//go:build !unix

package coding

import (
	"errors"
	"io"
	"os/exec"
)

func startTerminal(*exec.Cmd, io.Writer) (io.WriteCloser, func(), error) {
	return nil, nil, errors.New("PTY unavailable on this platform; use interactive=true without tty")
}
