// Package webui embeds the dashboard frontend assets.
package webui

import (
	"embed"
)

//go:embed index.html
var indexHTML string

//go:embed api.md
var apiMD string

//go:embed i18n.js
var i18nJS string

//go:embed sounds/*.oga
var sounds embed.FS

//go:embed icons/*.svg
var icons embed.FS

// the page's stylesheets and scripts, linked from index.html in load order
//
//go:embed css/*.css js/*.js
var assets embed.FS

// IndexHTML returns the raw embedded dashboard HTML.
func IndexHTML() string { return indexHTML }

// APIHelp returns the embedded API guide for AI agents and scripts.
func APIHelp() string { return apiMD }

// I18nJS returns the raw embedded i18n script source.
func I18nJS() string { return i18nJS }

// Sound returns the embedded alert sound sounds/<name>, false when unknown.
func Sound(name string) ([]byte, bool) {
	b, err := sounds.ReadFile("sounds/" + name)
	return b, err == nil
}

// Icon returns the embedded provider icon icons/<name>, false when unknown.
func Icon(name string) ([]byte, bool) {
	b, err := icons.ReadFile("icons/" + name)
	return b, err == nil
}

// Asset returns the embedded page asset at path (css/<name>.css, js/<name>.js),
// false when unknown.
func Asset(path string) ([]byte, bool) {
	b, err := assets.ReadFile(path)
	return b, err == nil
}
