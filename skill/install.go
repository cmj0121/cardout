// A skill's version, its install index and the script that writes its files.

package skill

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// VersionFile is the file, next to SKILL.md, that holds the installed skill's version.
// The server serves it from Version; it is not one of the embedded files, so it is not hashed.
const VersionFile = "VERSION"

// Version returns the agent's skill version: the first 12 hex characters of a SHA-256 over
// every file of that agent's skill, path and content, in path order. It changes exactly when one
// of its files is added, removed, renamed or edited; another agent's files never change it.
func (a *Agent) Version() string { return a.version() }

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

// Index renders the agent's own install index, naming every skill file under origin and the MCP
// endpoint. With bearer, every command sends Authorization: Bearer $CARDOUT_TOKEN; the token is never rendered.
func (a *Agent) Index(origin string, bearer bool) ([]byte, error) {
	return a.render(origin, bearer, nil)
}

// Index renders the root install index at /skill/: DefaultAgent's index, listing every agent
// and where its own index is.
func Index(origin string, bearer bool) ([]byte, error) {
	return Default().render(origin, bearer, AgentNames())
}

func (a *Agent) render(origin string, bearer bool, others []string) ([]byte, error) {
	var buf bytes.Buffer
	if err := a.index.Execute(&buf, struct {
		Origin  string
		Files   []string
		Bearer  bool
		Version string
		Agents  []string
		Block   string
	}{origin, a.InstallFiles(), bearer, a.Version(), others, a.block}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// InstallFiles lists every file an install of the agent's skill writes, in path order, with VersionFile last.
func (a *Agent) InstallFiles() []string {
	return append(slices.Clone(a.names()), VersionFile)
}

// InstallCommand returns one sh script that, run from the skill's directory, writes every file
// of the agent's skill byte for byte and VERSION. It names no host and carries no credential, so
// an agent that reached the server through an authenticated MCP session can update its skill with it alone.
func (a *Agent) InstallCommand() string { return a.install() }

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
