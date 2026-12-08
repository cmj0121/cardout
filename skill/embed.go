// Package skill holds the embedded CardOut skill of each agent CardOut serves and its install index.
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
	"testing/fstest"
	"text/template"
)

// The skill files of every agent, one directory each. A new agent adds its directory here,
// its install index template, and one entry in agents.
//
//go:embed cardout agent
var files embed.FS

//go:embed index.md.tmpl
var claudeIndexText string

//go:embed agent.md.tmpl
var agentIndexText string

// ProtocolFile is the agent-neutral protocol, kept once under the claude skill and shared by
// every agent whose instructions link to it.
const ProtocolFile = "references/protocol.md"

// DefaultAgent is the agent the root index, /skill/cardout/ and the MCP skill tools serve when
// no agent is named.
const DefaultAgent = "claude"

// LegacyDir is the path segment /skill/<LegacyDir>/ that keeps serving DefaultAgent's files,
// as it did before skills were served per agent.
const LegacyDir = "cardout"

// Agent is one agent's skill: its files, their version, and its install index.
type Agent struct {
	Name string

	fsys    fs.FS
	index   *template.Template
	names   func() []string
	version func() string
	install func() string
}

func newAgent(name string, fsys fs.FS, indexText string) *Agent {
	a := &Agent{Name: name, fsys: fsys, index: template.Must(template.New(name).Parse(indexText))}
	a.names = sync.OnceValue(func() []string { return fileNames(a.fsys) })
	a.version = sync.OnceValue(func() string { return hashFiles(a.fsys) })
	a.install = sync.OnceValue(func() string { return installScript(a.fsys, a.version()) })
	return a
}

func sub(dir string) fs.FS {
	s, err := fs.Sub(files, dir)
	if err != nil {
		panic(err)
	}
	return s
}

// withProtocol returns the files of dir with ProtocolFile added from the claude skill, so an agent's
// instructions link to the one protocol instead of a copy.
func withProtocol(dir string) fs.FS {
	out := fstest.MapFS{}
	for _, name := range fileNames(sub(dir)) {
		data, err := fs.ReadFile(sub(dir), name)
		if err != nil {
			panic(err)
		}
		out[name] = &fstest.MapFile{Data: data}
	}
	data, err := fs.ReadFile(sub("cardout"), ProtocolFile)
	if err != nil {
		panic(err)
	}
	out[ProtocolFile] = &fstest.MapFile{Data: data}
	return out
}

// agents lists every agent CardOut serves a skill for, in name order: agent is the agent-neutral
// instructions template (AGENTS.md) any MCP agent can use.
var agents = []*Agent{
	newAgent("agent", withProtocol("agent"), agentIndexText),
	newAgent("claude", sub("cardout"), claudeIndexText),
}

// Agents returns every agent CardOut serves a skill for, in name order.
func Agents() []*Agent { return slices.Clone(agents) }

// AgentNames returns the name of every agent, in name order.
func AgentNames() []string {
	names := make([]string, len(agents))
	for i, a := range agents {
		names[i] = a.Name
	}
	return names
}

// Lookup returns the agent named name; an empty name is DefaultAgent.
func Lookup(name string) (*Agent, bool) {
	if name == "" {
		name = DefaultAgent
	}
	for _, a := range agents {
		if a.Name == name {
			return a, true
		}
	}
	return nil, false
}

// Default returns DefaultAgent.
func Default() *Agent {
	a, _ := Lookup(DefaultAgent)
	return a
}

// Files returns the agent's skill files (for Claude: SKILL.md, references/...).
func (a *Agent) Files() fs.FS { return a.fsys }

// Files returns DefaultAgent's skill files.
func Files() fs.FS { return Default().Files() }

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
	}{origin, a.InstallFiles(), bearer, a.Version(), others}); err != nil {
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
