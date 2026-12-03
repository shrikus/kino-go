// Package client is KinoGo's web client as built by Vite (dist/), compiled into the server binary: the server is
// one file, and its client is always the one it was built with. ./build.sh builds the client first, then the
// server. A checkout without a build holds only dist/.keep: such a server says its client is not built in.
package client

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS is the built client: index.html, assets/, fonts/, the icons.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is a valid path: never
	}
	return sub
}
