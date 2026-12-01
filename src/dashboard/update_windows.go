//go:build windows

package dashboard

import (
	"os"
	"os/exec"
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
