// Package frontend embeds AgyMate's zero-bundler Web Dashboard and Sidecar UI assets.
package frontend

import (
	"embed"
	"io/fs"
)

//go:embed index.html tokens.css style.css i18n.js app.js logo.svg fonts/*.woff2
var assets embed.FS

// FS returns the embedded frontend root filesystem.
func FS() fs.FS {
	return assets
}
