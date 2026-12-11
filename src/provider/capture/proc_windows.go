//go:build windows

package capture

import (
	"os/exec"
	"strconv"
	"syscall"
)

const (
	createNewProcessGroup = 0x00000200
	createNoWindow        = 0x08000000
)

// Detach gives cmd its own hidden process group, so no console flashes up
// and KillTree can end it with all its children.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup | createNoWindow}
}

// KillTree ends a started cmd and every process it spawned (an npm .cmd
// shim leaves the real exe as a child, which Process.Kill would miss).
func KillTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	tk := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	Detach(tk)
	if tk.Run() != nil {
		cmd.Process.Kill()
	}
}
