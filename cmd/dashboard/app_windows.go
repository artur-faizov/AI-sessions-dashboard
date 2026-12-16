//go:build windows

package main

import (
	"os"
	"runtime"

	dashboard "github.com/artur-faizov/token-monitor/src/dashboard"
	"github.com/artur-faizov/token-monitor/src/winapp"
)

// windowApp is set by the installer build (Makefile windows-installer:
// -H windowsgui -X main.windowApp=1): the dashboard runs as an app in its own
// window, one instance per user, and quits when the window closes. The plain
// console build (CLI, JetBrains plugin) leaves it empty.
var windowApp string

func init() {
	if windowApp == "" {
		return
	}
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
