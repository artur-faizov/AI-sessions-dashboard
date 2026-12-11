//go:build !windows

package capture

import (
	"os/exec"
	"syscall"
)

// Detach starts cmd in its own process group, so KillTree can end it with
// all its children.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// KillTree ends a started cmd and every process in its group.
func KillTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) != nil {
		cmd.Process.Kill()
	}
}
