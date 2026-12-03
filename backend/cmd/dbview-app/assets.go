//go:build desktop

package main

import (
	"embed"
	"io/fs"
)

// web is a copy of frontend/dist made by `make app`. A module cannot embed files
// outside its own root, so the build copies the frontend in.
//
//go:embed all:web
var web embed.FS

// webAssets returns the frontend files with the "web" prefix removed.
func webAssets() fs.FS {
	sub, err := fs.Sub(web, "web")
	if err != nil {
		panic(err) // "web" is embedded above, so this cannot fail
	}
	return sub
}
