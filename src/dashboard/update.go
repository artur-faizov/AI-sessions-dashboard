package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Self-update from GitHub releases. The page asks GET /api/update (only when
// "check for updates" is on in its settings); POST /api/update/install
// downloads the asset that matches how this copy was installed, installs it
// and restarts the dashboard on the same port.

const releasesAPI = "https://api.github.com/repos/artur-faizov/AI-sessions-dashboard/releases/latest"

// install kinds
const (
	kindMacApp  = "mac-app" // AI Sessions Dashboard.app (cask or zip)
	kindDeb     = "deb"     // /usr/bin from the .deb
	kindWinApp  = "win-app" // per-user Windows installer
	kindBinary  = "binary"  // a downloaded standalone binary
	kindBrew    = "brew"    // Homebrew formula: brew upgrade does it
	kindPlugin  = "plugin"  // JetBrains plugin: the Marketplace does it
	kindDevelop = "dev"     // go run / -dev: never
)

const macZip = "ai-sessions-dashboard-mac.zip"

type ghAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

type ghRelease struct {
	Tag    string    `json:"tag_name"`
	URL    string    `json:"html_url"`
	Assets []ghAsset `json:"assets"`
}

type updateInfo struct {
	Current string `json:"current"`
	Latest  string `json:"latest,omitempty"`
	Newer   bool   `json:"newer"`
	Kind    string `json:"kind"`
	CanAuto bool   `json:"canAuto"` // POST /api/update/install will do it
	Hint    string `json:"hint,omitempty"`
	Page    string `json:"page,omitempty"`
	Error   string `json:"error,omitempty"`
}

var (
	updMu      sync.Mutex
	updCache   *ghRelease
	updChecked time.Time
	updBusy    bool
	updRestart func() // set by an installed update; Run calls it after the server stops
	updHTTP    = &http.Client{Timeout: 5 * time.Minute}
	// for tests
	updFetch = fetchLatest
	updExe   = os.Executable
)

func fetchLatest(ctx context.Context) (*ghRelease, error) {
	url := releasesAPI
	if u := os.Getenv("AISD_RELEASES_URL"); u != "" { // tests: a fake release
		url = u
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ai-sessions-dashboard/"+Version)
	resp, err := updHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub: %s", resp.Status)
	}
	var r ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, err
	}
	return &r, nil
}

// latestRelease is cached for 6 hours: the GitHub API allows 60 calls an hour.
func latestRelease(ctx context.Context) (*ghRelease, error) {
	updMu.Lock()
	defer updMu.Unlock()
	if updCache != nil && time.Since(updChecked) < 6*time.Hour {
		return updCache, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r, err := updFetch(ctx)
	if err != nil {
		return nil, err
	}
	updCache, updChecked = r, time.Now()
	return r, nil
}

// newerVersion reports whether dotted version a is above b ("3.2.10" > "3.2.9").
func newerVersion(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// installKind tells from the executable's path how this copy was installed.
func installKind(exe, goos string, dev bool) string {
	p := strings.ReplaceAll(exe, `\`, "/")
	lp := strings.ToLower(p)
	switch {
	case dev || strings.Contains(lp, "/go-build") || strings.Contains(lp, "/caches/go-build/"):
		return kindDevelop
	case os.Getenv("AI_SESSIONS_PLUGIN") != "",
		strings.Contains(lp, "/plugins/") && strings.Contains(lp, "/bin/"),
		// Linux IDEs keep plugins in ~/.local/share/JetBrains/<IDE>/<plugin>, no "plugins" dir
		strings.Contains(lp, "/jetbrains/") && strings.Contains(lp, "/ai-sessions-dashboard/bin/"):
		return kindPlugin
	case strings.Contains(lp, "/cellar/ai-sessions-dashboard/"):
		return kindBrew
	case goos == "darwin" && strings.HasSuffix(p, ".app/Contents/Resources/dashboard"):
		return kindMacApp
	case goos == "linux" && (p == "/usr/bin/ai-sessions-dashboard" || strings.HasPrefix(p, "/usr/lib/ai-sessions-dashboard/")):
		return kindDeb
	case goos == "windows" && strings.Contains(lp, "/programs/ai sessions dashboard/"):
		return kindWinApp
	}
	return kindBinary
}

// assetFor picks the release file for this install kind and platform.
func assetFor(r *ghRelease, kind, goos, goarch string) *ghAsset {
	match := func(f func(string) bool) *ghAsset {
		for i := range r.Assets {
			if f(r.Assets[i].Name) {
				return &r.Assets[i]
			}
		}
		return nil
	}
	binName := map[string]string{"darwin/arm64": "dashboard-mac-darwin", "linux/amd64": "dashboard-lin-x64",
		"linux/arm64": "dashboard-lin-arm64", "windows/amd64": "dashboard.exe"}[goos+"/"+goarch]
	switch kind {
	case kindMacApp:
		if a := match(func(n string) bool { return n == macZip }); a != nil {
			return a
		}
		// the .zip is built on a macOS runner that sometimes never starts:
		// then swap just the binary inside the .app
		return match(func(n string) bool { return n == binName })
	case kindDeb:
		a := "amd64"
		if goarch == "arm64" {
			a = "arm64"
		}
		return match(func(n string) bool { return strings.HasSuffix(n, "_"+a+".deb") })
	case kindWinApp:
		return match(func(n string) bool { return n == "ai-sessions-dashboard-setup.exe" })
	case kindBinary:
		return match(func(n string) bool { return n == binName })
	}
	return nil
}

func (s *server) updateInfo(ctx context.Context) updateInfo {
	exe, _ := updExe()
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	info := updateInfo{Current: Version, Kind: installKind(exe, runtime.GOOS, s.dev)}
	if info.Kind == kindDevelop {
		return info
	}
	r, err := latestRelease(ctx)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Latest, info.Page = strings.TrimPrefix(r.Tag, "v"), r.URL
	info.Newer = newerVersion(info.Latest, Version)
	switch info.Kind {
	case kindBrew:
		info.Hint = "brew upgrade ai-sessions-dashboard"
	case kindPlugin:
		info.Hint = "plugin"
	default:
		info.CanAuto = assetFor(r, info.Kind, runtime.GOOS, runtime.GOARCH) != nil
	}
	return info
}

func (s *server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.updateInfo(r.Context()))
}

// handleUpdateInstall downloads and installs the new version, answers, then
// restarts the dashboard.
func (s *server) handleUpdateInstall(w http.ResponseWriter, r *http.Request) {
	updMu.Lock()
	if updBusy {
		updMu.Unlock()
		writeJSON(w, 409, map[string]string{"error": "update already running"})
		return
	}
	updBusy = true
	updMu.Unlock()
	done := func() { updMu.Lock(); updBusy = false; updMu.Unlock() }

	info := s.updateInfo(r.Context())
	if !info.Newer || !info.CanAuto {
		done()
		writeJSON(w, 400, map[string]string{"error": "no update to install"})
		return
	}
	rel, _ := latestRelease(r.Context())
	asset := assetFor(rel, info.Kind, runtime.GOOS, runtime.GOARCH)
	exe, _ := updExe()
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	restart, err := installUpdate(info.Kind, exe, asset.Name, asset.URL, info.Latest)
	if err != nil {
		done()
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]string{"version": info.Latest})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	// Run calls restart once the server has stopped (frees the port first)
	go func() {
		time.Sleep(300 * time.Millisecond)
		updMu.Lock()
		updRestart = restart
		updMu.Unlock()
		if srv, _ := runningServer(); srv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			srv.Shutdown(ctx)
			cancel()
		} else {
			restart()
		}
	}()
}

func download(url, dir, name string) (string, error) {
	resp, err := updHTTP.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("download %s: %s", name, resp.Status)
	}
	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return "", err
	}
	return p, f.Close()
}

// restartEnv: the restarted dashboard keeps the port and does not open
// another browser tab — the open page reloads itself.
func restartEnv() []string {
	env := append(os.Environ(), "NO_BROWSER=1")
	if _, ln := runningServer(); ln != nil {
		env = append(env, "PORT="+strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	}
	return env
}

// installUpdate puts the new version in place and returns how to restart.
func installUpdate(kind, exe, asset, url, version string) (func(), error) {
	name := map[string]string{
		kindMacApp: "app.zip",
		kindBinary: filepath.Base(exe),
		kindDeb:    "ai-sessions-dashboard.deb",
		kindWinApp: "ai-sessions-dashboard-setup.exe",
	}[kind]
	if name == "" {
		return nil, errors.New("this install can't update itself")
	}
	tmp, err := os.MkdirTemp("", "ai-sessions-update-")
	if err != nil {
		return nil, err
	}
	p, err := download(url, tmp, name)
	if err != nil {
		return nil, err
	}
	switch kind {
	case kindMacApp:
		app := strings.TrimSuffix(exe, "/Contents/Resources/dashboard")
		if asset != macZip {
			if err := replaceMacBinary(p, exe, app, version); err != nil {
				return nil, err
			}
			break
		}
		if err := replaceMacApp(p, app, tmp); err != nil {
			return nil, err
		}
	case kindBinary:
		if err := replaceBinary(p, exe); err != nil {
			return nil, err
		}
	case kindDeb:
		// pkexec shows the system password dialog
		out, err := exec.Command("pkexec", "apt-get", "install", "-y", "--allow-downgrades", p).CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("apt-get install: %v: %s", err, lastLine(string(out)))
		}
	case kindWinApp:
		// the installer stops this process; run it once we are gone, then start the new exe
		return winInstallRestart(p, exe), nil
	}
	return execRestart(exe), nil
}

// winInstallScript is what cmd.exe runs after a Windows update: wait for
// this process to exit, install silently, start the new exe. It goes to
// cmd.exe as a raw command line (see winInstallRestart): Go's argument
// quoting writes inner quotes as \", which cmd.exe does not understand, so
// the installer never ran. ping, not timeout: timeout quits at once when
// there is no console ("Input redirection is not supported").
func winInstallScript(setup, exe string) string {
	return `ping -n 2 127.0.0.1 >nul & "` + setup + `" /S & start "" "` + exe + `"`
}

// pendingRestart returns the restart an installed update left for Run.
func pendingRestart() func() {
	updMu.Lock()
	defer updMu.Unlock()
	return updRestart
}

func lastLine(s string) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	return ls[len(ls)-1]
}

// replaceBinary swaps the running executable for the downloaded one. Windows
// can't overwrite a running exe but can rename it.
func replaceBinary(newPath, exe string) error {
	if err := os.Chmod(newPath, 0o755); err != nil {
		return err
	}
	old := exe + ".old"
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := moveFile(newPath, exe); err != nil {
		os.Rename(old, exe)
		return err
	}
	if runtime.GOOS != "windows" {
		os.Remove(old)
	}
	return nil
}

func moveFile(src, dst string) error {
	if os.Rename(src, dst) == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// replaceMacBinary puts a bare dashboard binary into the existing .app, sets
// its version and signs the bundle again (ad hoc, as macos-app.sh does: the
// new file breaks the old signature).
func replaceMacBinary(newPath, exe, app, version string) error {
	if err := replaceBinary(newPath, exe); err != nil {
		return err
	}
	if version != "" {
		plist := filepath.Join(app, "Contents", "Info.plist")
		for _, k := range []string{"CFBundleShortVersionString", "CFBundleVersion"} {
			exec.Command("plutil", "-replace", k, "-string", version, plist).Run()
		}
	}
	// not fatal (macos-app.sh ignores it too): the new binary is already in
	// place and runs without the bundle seal, so still restart into it
	if out, err := exec.Command("codesign", "--force", "--deep", "-s", "-", app).CombinedOutput(); err != nil {
		fmt.Printf("update: codesign %s: %v: %s\n", app, err, lastLine(string(out)))
	}
	exec.Command("xattr", "-dr", "com.apple.quarantine", app).Run()
	return nil
}

// replaceMacApp unpacks the new .app next to the old one and swaps them.
func replaceMacApp(zipPath, app, tmp string) error {
	unz := filepath.Join(tmp, "unz")
	if out, err := exec.Command("ditto", "-x", "-k", zipPath, unz).CombinedOutput(); err != nil {
		return fmt.Errorf("unzip: %v: %s", err, out)
	}
	ents, _ := os.ReadDir(unz)
	var src string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".app") {
			src = filepath.Join(unz, e.Name())
		}
	}
	if src == "" {
		return errors.New("no .app in the downloaded zip")
	}
	staged := app + ".new"
	os.RemoveAll(staged)
	if out, err := exec.Command("ditto", src, staged).CombinedOutput(); err != nil {
		return fmt.Errorf("copy app (is %s writable?): %v: %s", filepath.Dir(app), err, out)
	}
	old := filepath.Join(tmp, "old.app")
	if err := os.Rename(app, old); err != nil {
		os.RemoveAll(staged)
		return err
	}
	if err := os.Rename(staged, app); err != nil {
		os.Rename(old, app)
		return err
	}
	exec.Command("xattr", "-dr", "com.apple.quarantine", app).Run()
	return nil
}
