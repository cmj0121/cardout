// Package web holds the embedded static assets served by the CardOut web UI.
package web

import (
	"embed"
	"io/fs"
)

// static is everything the browser is served; the JS unit tests live in tests/,
// outside it, so nothing here needs hiding.
//
//go:embed static
var static embed.FS

// Assets returns the static web assets rooted at the static directory.
func Assets() fs.FS {
	return mustSub(static, "static")
}

// mustSub roots fsys at dir; dir is a fixed path, so an error is a build mistake.
func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
