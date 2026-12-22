//go:build windows && winapp

// Package winapp is the Windows app shell: the dashboard in its own window
// (WebView2, part of Windows 10/11), one instance per user, and the process
// quits when the window closes. Used by the GUI build of dashboard.exe that
// the installer ships; the console build (CLI, JetBrains plugin) never calls it.
package winapp

import (
	"net/url"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

// Title is the window title; a second launch finds the window by it.
const Title = "AI Sessions Dashboard"

const (
	className   = "webview" // go-webview2's window class
	mutexName   = `Local\AISessionsDashboardApp`
	waitFirst   = 10 * time.Second // how long a second launch waits for the first one's window
	swRestore   = 9
	wmSetIcon   = 0x0080
	iconSmall   = 0
	iconBig     = 1
	spiWorkArea = 0x0030
)

var (
	user32                            = windows.NewLazySystemDLL("user32.dll")
	shell32                           = windows.NewLazySystemDLL("shell32.dll")
	procFindWindowW                   = user32.NewProc("FindWindowW")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procIsIconic                      = user32.NewProc("IsIconic")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procSendMessageW                  = user32.NewProc("SendMessageW")
	procMessageBoxW                   = user32.NewProc("MessageBoxW")
	procSystemParametersInfoW         = user32.NewProc("SystemParametersInfoW")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	procExtractIconExW                = shell32.NewProc("ExtractIconExW")
)

// held for the whole life of the process: its existence means "running".
var instanceMutex windows.Handle

// Claim makes this process the only app instance. The named mutex exists
// while any instance holds a handle to it, so "already exists" means another
// one runs (or is still starting, or exiting after an update). Until the
// deadline: if its window shows up, bring it to the front and return false
// (the caller exits); if the mutex goes away, take it and return true.
func Claim() bool {
	name, _ := windows.UTF16PtrFromString(mutexName)
	deadline := time.Now().Add(waitFirst)
	for {
		h, err := windows.CreateMutex(nil, false, name)
		if h == 0 {
			return true // no mutex, no single-instance guard; better than not starting
		}
		if err != windows.ERROR_ALREADY_EXISTS {
			instanceMutex = h // held until the process exits
			return true
		}
		windows.CloseHandle(h)
		if hwnd := findWindow(); hwnd != 0 {
			activate(hwnd)
			return false
		}
		if time.Now().After(deadline) {
			return false // running but never showed a window: no second server
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func findWindow() uintptr {
	cls, _ := windows.UTF16PtrFromString(className)
	title, _ := windows.UTF16PtrFromString(Title)
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)))
	return hwnd
}

// activate restores and raises a window. The process the user just launched
// may set the foreground window, so this works from the second instance.
func activate(hwnd uintptr) {
	if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
		procShowWindow.Call(hwnd, swRestore)
	}
	procSetForegroundWindow.Call(hwnd)
}

// Window shows url in the app window and returns when the user closes it or
// stopped is closed. It matches dashboard.AppWindow. Call it on the main
// thread (runtime.LockOSThread in an init): WebView2 and the window live there.
func Window(pageURL string, stopped <-chan struct{}) {
	// sharp text on scaled displays (otherwise Windows stretches a 96-dpi bitmap)
	if procSetProcessDpiAwarenessContext.Find() == nil { // Windows 10 1703+
		procSetProcessDpiAwarenessContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
	}

	// The profile folder goes in through the environment, which WebView2 reads
	// itself and which wins over the argument: go-webview2 passes the path as
	// a pointer Go may free before WebView2 reads it, which created folders
	// with garbage names in the working directory.
	data := dataPath()
	os.Setenv("WEBVIEW2_USER_DATA_FOLDER", data)

	w, h := windowSize()
	wv := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  data,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  Title,
			Width:  w,
			Height: h,
			Center: true,
		},
	})
	os.Unsetenv("WEBVIEW2_USER_DATA_FOLDER") // not for the browser or an update restart
	if wv == nil {
		messageBox("AI Sessions Dashboard needs the Microsoft Edge WebView2 Runtime, " +
			"which is part of Windows 10 and 11. Install it from " +
			"https://go.microsoft.com/fwlink/p/?LinkId=2124703 and start the dashboard again.")
		return
	}
	setIcon(uintptr(wv.Window()))

	// Links to other sites open in the system browser, not inside the app.
	wv.Bind("__openExternal", openExternal)
	wv.Init(externalLinksJS)
	// the page shows its address on top: the window has no address bar
	wv.Init(`window.__AISD_APP = true;`)

	go func() {
		<-stopped
		wv.Destroy() // WM_CLOSE to the window; its WM_DESTROY ends Run on the UI thread
	}()
	wv.Navigate(pageURL)
	wv.Run()
}

// externalLinksJS sends clicks on links to other origins and window.open
// calls to the system browser.
const externalLinksJS = `(() => {
  const ext = (u) => {
    try {
      const x = new URL(u, location.href);
      if (x.origin !== location.origin && /^https?:$/.test(x.protocol)) { window.__openExternal(x.href); return true; }
    } catch (e) {}
    return false;
  };
  document.addEventListener('click', (e) => {
    const a = e.target.closest && e.target.closest('a[href]');
    if (a && ext(a.href)) e.preventDefault();
  }, true);
  const open = window.open;
  window.open = (u, ...rest) => ext(u) ? null : open.call(window, u, ...rest);
})();`

func openExternal(u string) {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") {
		return
	}
	verb, _ := windows.UTF16PtrFromString("open")
	target, _ := windows.UTF16PtrFromString(p.String())
	windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

// windowSize is 1440x900 (at 100% scale), shrunk to 90% of the work area on
// smaller screens.
func windowSize() (uint, uint) {
	scale := 1.0
	if procGetDpiForSystem.Find() == nil { // Windows 10 1607+
		if dpi, _, _ := procGetDpiForSystem.Call(); dpi != 0 {
			scale = float64(dpi) / 96
		}
	}
	w, h := uint(1440*scale), uint(900*scale)
	var r struct{ Left, Top, Right, Bottom int32 }
	if ok, _, _ := procSystemParametersInfoW.Call(spiWorkArea, 0, uintptr(unsafe.Pointer(&r)), 0); ok != 0 {
		if maxW := uint(float64(r.Right-r.Left) * 0.9); w > maxW {
			w = maxW
		}
		if maxH := uint(float64(r.Bottom-r.Top) * 0.9); h > maxH {
			h = maxH
		}
	}
	return w, h
}

// dataPath keeps WebView2's profile (cache, localStorage) next to other
// per-user app data instead of the library default under Roaming.
func dataPath() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "AI Sessions Dashboard", "WebView2")
}

// setIcon gives the window (title bar, taskbar, Alt+Tab) the exe's icon.
func setIcon(hwnd uintptr) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	p, _ := windows.UTF16PtrFromString(exe)
	var big, small uintptr
	procExtractIconExW.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&big)), uintptr(unsafe.Pointer(&small)), 1)
	if big != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconBig, big)
	}
	if small != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, small)
	}
}

func messageBox(text string) {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString(Title)
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x10) // MB_ICONERROR
}
