// Package skill holds the embedded CardOut skill for agents and its install index.
package skill

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"io/fs"
	"sync"
	"text/template"
)

//go:embed cardout
var files embed.FS

//go:embed index.md.tmpl
var indexText string

var index = template.Must(template.New("index").Parse(indexText))

// Files returns the skill files rooted at the cardout directory (SKILL.md, references/...).
func Files() fs.FS {
	sub, err := fs.Sub(files, "cardout")
	if err != nil {
		panic(err)
	}
	return sub
}

// VersionFile is the file, next to SKILL.md, that holds the installed skill's version.
// The server serves it from Version; it is not one of the embedded files, so it is not hashed.
const VersionFile = "VERSION"

// Version returns the skill's version: the first 12 hex characters of a SHA-256 over every
// skill file's path and content, in path order. It changes exactly when a file is added,
// removed, renamed or edited.
var Version = sync.OnceValue(func() string { return hashFiles(Files()) })

func hashFiles(fsys fs.FS) string {
	h := sha256.New()
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		for _, part := range [][]byte{[]byte(path), data} {
			h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(part))))
			h.Write(part)
		}
		return nil
	})
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// Index renders the install index, naming every skill file under origin and the MCP endpoint.
// With bearer, every command sends Authorization: Bearer $CARDOUT_TOKEN; the token is never rendered.
func Index(origin string, bearer bool) ([]byte, error) {
	var names []string
	err := fs.WalkDir(Files(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			names = append(names, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	names = append(names, VersionFile)

	var buf bytes.Buffer
	if err := index.Execute(&buf, struct {
		Origin  string
		Files   []string
		Bearer  bool
		Version string
	}{origin, names, bearer, Version()}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
