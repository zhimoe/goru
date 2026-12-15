//go:build windows

package coding

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"

	"github.com/zhimoe/mote/internal/proc"
	"github.com/zhimoe/mote/internal/sandbox"
)

// buildShellCommand constructs a Windows cmd.exe command using SysProcAttr.CmdLine
// directly so Go's MSVCRT argv escaping does not corrupt quoted shell commands.
// /d disables AutoRun registry commands and /s strips a single outer quote pair.
func buildShellCommand(ctx context.Context, sb *sandbox.Sandbox, command string) (*exec.Cmd, error) {
	cmd, err := sb.Command(ctx, "cmd.exe")
	if err != nil {
		return nil, err
	}
	proc.ConfigureGroup(cmd)
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = fmt.Sprintf(`cmd.exe /d /s /c "%s"`, command)
	return cmd, nil
}
