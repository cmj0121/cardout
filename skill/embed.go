// Package skill holds the embedded CardOut skill for agents and its install index.
package skill

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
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
	for _, path := range fileNames(fsys) {
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			panic(err)
		}
		for _, part := range [][]byte{[]byte(path), data} {
			h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(part))))
			h.Write(part)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// fileNames lists the regular files of fsys in path order. The embedded files cannot fail
// to walk, so an error is a broken build and panics, as in Files.
func fileNames(fsys fs.FS) []string {
	var names []string
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, path)
		}
		return err
	})
	if err != nil {
		panic(err)
	}
	return names
}

// embeddedNames is fileNames of Files, listed once.
var embeddedNames = sync.OnceValue(func() []string { return fileNames(Files()) })

// Index renders the install index, naming every skill file under origin and the MCP endpoint.
// With bearer, every command sends Authorization: Bearer $CARDOUT_TOKEN; the token is never rendered.
func Index(origin string, bearer bool) ([]byte, error) {
	names := InstallFiles()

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

// InstallFiles lists every file an install writes, in path order, with VersionFile last.
func InstallFiles() []string {
	return append(slices.Clone(embeddedNames()), VersionFile)
}

// InstallCommand returns one sh script that, run from the skill's directory, writes every skill
// file byte for byte and VERSION. It names no host and carries no credential, so an agent that
// reached the server through an authenticated MCP session can update its skill with it alone.
var InstallCommand = sync.OnceValue(func() string { return installScript(Files(), Version()) })

// installScript writes each file of fsys through a quoted heredoc, whose delimiter is a line no
// file holds, so no content is expanded. A heredoc always ends in a newline, so a non-empty file
// without one cannot be written and panics: the embedded files are checked by a test.
func installScript(fsys fs.FS, version string) string {
	names := fileNames(fsys)
	var b strings.Builder
	b.WriteString("set -e\n")
	made := map[string]bool{".": true}
	for _, name := range names {
		if dir := path.Dir(name); !made[dir] {
			made[dir] = true
			fmt.Fprintf(&b, "mkdir -p '%s'\n", dir)
		}
	}
	for _, name := range names {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			panic(err)
		}
		if len(data) > 0 && data[len(data)-1] != '\n' {
			panic("skill file " + name + " does not end in a newline")
		}
		delim := heredocDelimiter(string(data))
		fmt.Fprintf(&b, "cat > '%s' <<'%s'\n%s%s\n", name, delim, data, delim)
	}
	fmt.Fprintf(&b, "printf '%%s\\n' '%s' > '%s'\n", version, VersionFile)
	return b.String()
}

// heredocDelimiter returns CARDOUT_EOF, lengthened with underscores until no line of text equals it.
func heredocDelimiter(text string) string {
	lines := strings.Split(text, "\n")
	delim := "CARDOUT_EOF"
	for slices.Contains(lines, delim) {
		delim += "_"
	}
	return delim
}
