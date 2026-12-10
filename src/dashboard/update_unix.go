//go:build !windows

package dashboard

import (
	"os"
	"syscall"
)

// execRestart replaces this process with the (new) exe, same args, same port.
func execRestart(exe string) func() {
	return func() {
		syscall.Exec(exe, os.Args, restartEnv())
		os.Exit(1) // exec failed: let the launcher start it again
	}
}

// winInstallRestart is only used on Windows.
func winInstallRestart(setup, exe string) func() { return execRestart(exe) }
