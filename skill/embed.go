// Package skill holds the embedded CardOut skill for agents and its install index.
package skill

import (
	"bytes"
	"embed"
	"io/fs"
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

	var buf bytes.Buffer
	if err := index.Execute(&buf, struct {
		Origin string
		Files  []string
		Bearer bool
	}{origin, names, bearer}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
