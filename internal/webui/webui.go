// Package webui embeds the built web UI. The dist folder is filled by `npm run build` in web/;
// a fresh clone holds only a placeholder, and the server then explains that the UI is not built.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the built UI, rooted at its index.html.
func FS() fs.FS {
	// Sub fails only for an invalid path, and "dist" is a constant that is valid.
	sub, _ := fs.Sub(dist, "dist")
	return sub
}
