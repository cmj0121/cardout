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

//go:embed grok.md.tmpl
var grokIndexText string

// grokOverlay holds only what Grok's instructions change in the agent-neutral template: its skill
// frontmatter, its title paragraph and its Platform notes.
//
//go:embed grok/overlay.md
var grokOverlay string

//go:embed codex.md.tmpl
var codexIndexText string

// codexOverlay holds only what Codex's instructions change in the agent-neutral template: its title
// paragraph and its Platform notes.
//
//go:embed codex/overlay.md
var codexOverlay string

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
	block   string
	names   func() []string
	version func() string
	install func() string
}

func newAgent(name string, fsys fs.FS, indexText string) *Agent {
	return newAgentWithBlock(name, fsys, indexText, "")
}

// newAgentWithBlock is newAgent for an agent whose install also keeps an instructions block in a file it does not
// own: block is the sh script, run after the files are written, that does so.
func newAgentWithBlock(name string, fsys fs.FS, indexText, block string) *Agent {
	a := &Agent{Name: name, fsys: fsys, index: template.Must(template.New(name).Parse(indexText)), block: block}
	a.names = sync.OnceValue(func() []string { return fileNames(a.fsys) })
	a.version = sync.OnceValue(func() string { return hashFiles(a.fsys) })
	a.install = sync.OnceValue(func() string { return installScript(a.fsys, a.version()) + a.block })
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
// instructions template (AGENTS.md) any MCP agent can use; codex is that template as the Codex CLI's
// AGENTS.md instructions; grok is that template as a Grok Build skill.
var agents = []*Agent{
	newAgent("agent", withProtocol("agent"), agentIndexText),
	newAgent("claude", sub("cardout"), claudeIndexText),
	newAgentWithBlock("codex", composedFiles("codex", "AGENTS.md", codexOverlay), codexIndexText, codexBlock),
	newAgent("grok", composedFiles("grok", "SKILL.md", grokOverlay), grokIndexText),
}

// composedFiles returns an agent's files: file composed from the agent-neutral template and its overlay, and the
// shared protocol.
func composedFiles(agent, file, overlay string) fs.FS {
	template, err := fs.ReadFile(sub("agent"), "AGENTS.md")
	if err != nil {
		panic(err)
	}
	protocol, err := fs.ReadFile(sub("cardout"), ProtocolFile)
	if err != nil {
		panic(err)
	}
	return fstest.MapFS{
		file:         &fstest.MapFile{Data: []byte(compose(agent, string(template), overlay))},
		ProtocolFile: &fstest.MapFile{Data: protocol},
	}
}

// platformNotes is the heading of the template section an agent's overlay replaces with its own notes.
const platformNotes = "\n## Platform notes\n"

// compose builds an agent's instructions from the agent-neutral template: the overlay's frontmatter first when it
// has one, the overlay's title paragraph and Platform notes in place of the template's, and the agent's name in
// place of agent for the skill tools and the protocol's path. A template that no longer has a piece the overlay
// changes panics, so a test catches the drift.
func compose(agent, template, overlay string) string {
	var front string
	body := overlay
	if strings.HasPrefix(overlay, "---\n") {
		var ok bool
		front, body, ok = strings.Cut(strings.TrimPrefix(overlay, "---\n"), "\n---\n")
		if !ok {
			panic(agent + " overlay does not close its frontmatter")
		}
		front = "---\n" + front + "\n---\n\n"
	}
	intro, notes, ok := strings.Cut(strings.TrimLeft(body, "\n"), platformNotes)
	head, _, ok2 := strings.Cut(template, platformNotes)
	if !ok || !ok2 {
		panic(agent + " overlay or agent template lacks its Platform notes")
	}
	title, rest, ok := strings.Cut(head, "\n\n")
	_, rest, ok2 = strings.Cut(rest, "\n\n")
	if !ok || !ok2 || !strings.HasPrefix(intro, title+"\n\n") {
		panic(agent + " overlay and agent template do not share their title")
	}
	text := front + strings.TrimRight(intro, "\n") + "\n\n" + rest + platformNotes + notes
	for _, r := range []struct {
		old, new string
		n        int
	}{
		{"with `agent` `agent`", "with `agent` `" + agent + "`", 2},
		{"`/skill/agent/", "`/skill/" + agent + "/", 1},
	} {
		if got := strings.Count(text, r.old); got != r.n {
			panic(fmt.Sprintf("agent template has %d of %q, %s overlay expects %d", got, r.old, agent, r.n))
		}
		text = strings.ReplaceAll(text, r.old, r.new)
	}
	return text
}

// The lines that open and close the CardOut block in an instructions file CardOut does not own.
const (
	blockBegin = "<!-- BEGIN CARDOUT -->"
	blockEnd   = "<!-- END CARDOUT -->"
)

// codexBlock keeps the CardOut block in the Codex instructions file CARDOUT_AGENTS_MD names, else ../AGENTS.md
// (Codex's global AGENTS.md beside ~/.codex/cardout/). Run from the directory holding Codex's AGENTS.md, it writes
// a block pointing there between blockBegin and blockEnd: in place of the file's block when it has one, else at its
// end, creating the file when missing. Every other line stays as it was, and the file is rewritten in place, so a
// link or its mode is kept. Markers that do not pair stop it before it writes.
//
//go:embed codex/block.sh
var codexBlock string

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
