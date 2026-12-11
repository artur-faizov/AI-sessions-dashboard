package dashboard

import (
	"os"
	"strings"

	webui "github.com/artur-faizov/token-monitor/src"
)

// devRead returns the file at path when dev is set and it is readable, else
// the embedded fallback.
func devRead(dev bool, path string, embedded func() string) string {
	if dev {
		if b, err := os.ReadFile(path); err == nil {
			return string(b)
		}
	}
	return embedded()
}

// loadPage returns the dashboard HTML with the {{VERSION}} placeholder substituted.
func loadPage(dev bool) string {
	return strings.ReplaceAll(devRead(dev, "src/index.html", webui.IndexHTML), "{{VERSION}}", Version)
}

// loadHelp returns the API guide (src/api.md).
func loadHelp(dev bool) string { return devRead(dev, "src/api.md", webui.APIHelp) }

// loadI18n returns the i18n script source.
func loadI18n(dev bool) string { return devRead(dev, "src/i18n.js", webui.I18nJS) }

// loadAsset returns the page asset at path (css/<name>.css, js/<name>.js under
// src/), false when unknown. Like the page, dev mode reads it from disk.
func loadAsset(dev bool, path string) ([]byte, bool) {
	if dev {
		if b, err := os.ReadFile("src/" + path); err == nil {
			return b, true
		}
	}
	return webui.Asset(path)
}
