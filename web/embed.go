// Package web holds the Hub's front end: React, Tailwind and shadcn/ui, with
// its fonts bundled. `npm run build` writes it to dist/, which is embedded
// into the Hub binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist is the built front end (index.html at its root). It holds only a
// placeholder until `npm run build` has run.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
