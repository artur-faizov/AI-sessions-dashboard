//go:build windows

package dashboard

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// execRestart starts the (new) exe on the same port and exits this one.
func execRestart(exe string) func() {
	return func() {
		cmd := exec.Command(exe, os.Args[1:]...)
		cmd.Env = restartEnv()
		cmd.Start()
		os.Exit(0)
	}
}

const (
	createNewProcessGroup = 0x00000200
	createNoWindow        = 0x08000000
)

// winInstallRestart runs the downloaded installer once this process has
// exited, then starts the new exe. cmd.exe gets a hand-built command line
// (/s strips only the outer quotes) and its own hidden console, so it
// outlives us.
func winInstallRestart(setup, exe string) func() {
	return func() {
		comspec := os.Getenv("ComSpec")
		if comspec == "" {
			comspec = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
		}
		cmd := exec.Command(comspec)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CmdLine:       `/d /s /c "` + winInstallScript(setup, exe) + `"`,
			CreationFlags: createNewProcessGroup | createNoWindow,
		}
		cmd.Env = restartEnv()
		cmd.Start()
		os.Exit(0)
	}
}
