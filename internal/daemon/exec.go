package daemon

import (
	"context"
	"os/exec"
	"syscall"
)

func execLookPath(name string) (string, error) {
	return exec.LookPath(name)
}

func execCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

func cmdSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
