// Package web holds the embedded static assets served by the CardOut web UI.
package web

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed static
var static embed.FS

// Assets returns the static web assets rooted at the static directory, without
// the JS unit tests that live beside them.
func Assets() fs.FS {
	return served{mustSub(static, "static")}
}

// served hides the *.test.js files of an asset tree: they cannot be opened and no
// directory lists them. //go:embed cannot leave them out, so their bytes stay in
// the binary. fs.Stat, fs.ReadDir, fs.ReadFile and fs.Glob all go through Open.
type served struct{ fsys fs.FS }

func (s served) Open(name string) (fs.File, error) {
	if isTest(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	f, err := s.fsys.Open(name)
	if dir, ok := f.(fs.ReadDirFile); ok {
		return servedDir{dir}, nil
	}
	return f, err
}

// servedDir is an open directory that skips the test files among its entries.
type servedDir struct{ fs.ReadDirFile }

func (d servedDir) ReadDir(n int) ([]fs.DirEntry, error) {
	for {
		entries, err := d.ReadDirFile.ReadDir(n)
		kept := make([]fs.DirEntry, 0, len(entries))
		for _, e := range entries {
			if !isTest(e.Name()) {
				kept = append(kept, e)
			}
		}
		// A batch holding only test files must not look like the end of the directory.
		if n <= 0 || len(kept) > 0 || err != nil {
			return kept, err
		}
	}
}

// isTest reports whether any element of name is a test file's name, so nothing
// inside a directory named like one is reachable either.
func isTest(name string) bool {
	for _, elem := range strings.Split(name, "/") {
		if strings.HasSuffix(elem, ".test.js") {
			return true
		}
	}
	return false
}

// mustSub roots fsys at dir; dir is a fixed path, so an error is a build mistake.
func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
