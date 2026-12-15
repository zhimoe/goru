//go:build !windows

package coding

import (
	"context"
	"os/exec"

	"github.com/zhimoe/mote/internal/proc"
	"github.com/zhimoe/mote/internal/sandbox"
)

func buildShellCommand(ctx context.Context, sb *sandbox.Sandbox, command string) (*exec.Cmd, error) {
	cmd, err := sb.Command(ctx, "sh", "-c", command)
	if err != nil {
		return nil, err
	}
	proc.ConfigureGroup(cmd)
	return cmd, nil
}
