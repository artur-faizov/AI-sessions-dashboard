package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"3.2.6", "3.2.5", true}, {"3.2.10", "3.2.9", true}, {"v4.0", "3.9.9", true},
		{"3.2.5", "3.2.5", false}, {"3.2.4", "3.2.5", false}, {"3.2", "3.2.0", false}} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestInstallKind(t *testing.T) {
	for _, c := range []struct{ exe, goos, want string }{
		{"/Applications/AI Sessions Dashboard.app/Contents/Resources/dashboard", "darwin", kindMacApp},
		{"/opt/homebrew/Cellar/ai-sessions-dashboard/3.2.5/bin/ai-sessions-dashboard", "darwin", kindBrew},
		{"/home/linuxbrew/.linuxbrew/Cellar/ai-sessions-dashboard/3.2.5/bin/ai-sessions-dashboard", "linux", kindBrew},
		{"/Users/u/Library/Application Support/JetBrains/GoLand2026.3/plugins/ai-sessions-dashboard/bin/dashboard-mac-darwin", "darwin", kindPlugin},
		{"/home/u/.local/share/JetBrains/GoLand2026.3/ai-sessions-dashboard/bin/dashboard-lin-x64", "linux", kindPlugin},
		{"/usr/bin/ai-sessions-dashboard", "linux", kindDeb},
		{`C:\Users\u\AppData\Local\Programs\AI Sessions Dashboard\dashboard.exe`, "windows", kindWinApp},
		{"/Users/u/Downloads/dashboard", "darwin", kindBinary},
		{"/var/folders/x/T/go-build123/b001/exe/dashboard", "darwin", kindDevelop},
	} {
		if got := installKind(c.exe, c.goos, false); got != c.want {
			t.Errorf("installKind(%q) = %s, want %s", c.exe, got, c.want)
		}
	}
}

func TestAssetFor(t *testing.T) {
	r := &ghRelease{Assets: []ghAsset{{Name: "dashboard-mac-darwin"}, {Name: "dashboard-lin-x64"}, {Name: "dashboard.exe"},
		{Name: "ai-sessions-dashboard-mac.zip"}, {Name: "ai-sessions-dashboard_3.2.6_amd64.deb"},
		{Name: "ai-sessions-dashboard_3.2.6_arm64.deb"}, {Name: "ai-sessions-dashboard-setup.exe"}}}
	for _, c := range []struct{ kind, goos, goarch, want string }{
		{kindMacApp, "darwin", "arm64", "ai-sessions-dashboard-mac.zip"},
		{kindDeb, "linux", "arm64", "ai-sessions-dashboard_3.2.6_arm64.deb"},
		{kindWinApp, "windows", "amd64", "ai-sessions-dashboard-setup.exe"},
		{kindBinary, "linux", "amd64", "dashboard-lin-x64"},
		{kindBinary, "windows", "amd64", "dashboard.exe"},
	} {
		a := assetFor(r, c.kind, c.goos, c.goarch)
		if a == nil || a.Name != c.want {
			t.Errorf("assetFor(%s %s/%s) = %v, want %s", c.kind, c.goos, c.goarch, a, c.want)
		}
	}
	// no .zip in the release (the macOS job did not run): the bare binary
	noZip := &ghRelease{Assets: []ghAsset{{Name: "dashboard-mac-darwin"}, {Name: "dashboard-lin-x64"}}}
	if a := assetFor(noZip, kindMacApp, "darwin", "arm64"); a == nil || a.Name != "dashboard-mac-darwin" {
		t.Errorf("mac app without zip: %v, want dashboard-mac-darwin", a)
	}
	if a := assetFor(r, kindBrew, "darwin", "arm64"); a != nil {
		t.Errorf("brew must not get an asset: %v", a)
	}
}

func TestUpdateEndpoint(t *testing.T) {
	oldF, oldE := updFetch, updExe
	defer func() { updFetch, updExe = oldF, oldE; updCache = nil }()
	updCache = nil
	updFetch = func(context.Context) (*ghRelease, error) {
		return &ghRelease{Tag: "v99.0.0", Assets: []ghAsset{{Name: "ai-sessions-dashboard-mac.zip"}, {Name: "dashboard-mac-darwin"},
			{Name: "dashboard-lin-x64"}, {Name: "dashboard-lin-arm64"}, {Name: "dashboard.exe"}}}, nil
	}
	updExe = func() (string, error) { return "/Users/u/Downloads/dashboard", nil }
	s := newServer(false, nil)
	info := s.updateInfo(context.Background())
	if !info.Newer || info.Latest != "99.0.0" || info.Kind != kindBinary {
		t.Fatalf("info = %+v", info)
	}
	if time.Since(updChecked) > time.Minute {
		t.Fatal("not cached")
	}
	// install without the header is refused
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/update/install", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("install without header: %d", rec.Code)
	}
}

// The Windows update script must reach cmd.exe with plain quotes: Go's \"
// escaping made cmd.exe fail to find the installer (update to 3.4.0 failed).
func TestWinInstallScript(t *testing.T) {
	got := winInstallScript(`C:\Users\u\AppData\Local\Temp\ai-sessions-update-1\ai-sessions-dashboard-setup.exe`,
		`C:\Users\u\AppData\Local\Programs\AI Sessions Dashboard\dashboard.exe`)
	want := `ping -n 2 127.0.0.1 >nul & "C:\Users\u\AppData\Local\Temp\ai-sessions-update-1\ai-sessions-dashboard-setup.exe" /S & ` +
		`start "" "C:\Users\u\AppData\Local\Programs\AI Sessions Dashboard\dashboard.exe"`
	if got != want {
		t.Errorf("winInstallScript =\n%s\nwant\n%s", got, want)
	}
}
