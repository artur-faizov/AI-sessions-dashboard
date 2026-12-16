//go:build windows && winapp

package main

import (
	"os"
	"runtime"

	dashboard "github.com/artur-faizov/token-monitor/src/dashboard"
	"github.com/artur-faizov/token-monitor/src/winapp"
)

// Only in the installer's build (Makefile windows-app: -tags winapp
// -H windowsgui): the dashboard runs as an app in its own window, one
// instance per user, and quits when the window closes. The plain console
// build (CLI, JetBrains plugin) has none of it.
func init() {
	if len(os.Args) > 1 && os.Args[1] == "statusline" {
		return
	}
	if !winapp.Claim() {
		os.Exit(0) // already running: its window was brought to the front
	}
	// WebView2 and the window must live on the main thread, which runs main;
	// init runs there, and locking keeps the main goroutine on it.
	runtime.LockOSThread()
	dashboard.AppWindow = winapp.Window
}
