// Package web embeds the compiled Angular UI (built into web/dist/web/browser) so the
// server ships it inside the binary — no -webroot flag or external files needed.
package web

import (
	"embed"
	"io/fs"
)

// The pattern is the whole dist dir (kept in git via dist/.gitkeep) so a fresh clone
// compiles before the UI is built; the server then just has no UI files to serve.
//
//go:embed all:dist
var dist embed.FS

// FS returns the UI files rooted at the app shell (index.html).
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist/web/browser")
	if err != nil {
		panic(err)
	}
	return sub
}
