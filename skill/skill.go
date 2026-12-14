// Package skill holds the embedded CardOut skill of each agent CardOut serves: this file is the
// agents, their embedded files and how to look one up; compose.go builds the composed ones and
// install.go versions and installs them.
package skill

import (
	"embed"
	"io/fs"
	"slices"
	"sync"
	"text/template"
)

// The skill files of every agent, one directory each. A new agent adds its directory here,
// its install index template, and one entry in agents.
//
//go:embed cardout agent
var files embed.FS

//go:embed index/claude.md.tmpl
var claudeIndexText string

//go:embed index/agent.md.tmpl
var agentIndexText string

//go:embed index/grok.md.tmpl
var grokIndexText string

// grokOverlay holds only what Grok's instructions change in the agent-neutral template: its skill
// frontmatter, its title paragraph and its Platform notes.
//
//go:embed grok/overlay.md
var grokOverlay string

//go:embed index/codex.md.tmpl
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

// agents lists every agent CardOut serves a skill for, in name order: agent is the agent-neutral
// instructions template (AGENTS.md) any MCP agent can use; codex is that template as the Codex CLI's
// AGENTS.md instructions; grok is that template as a Grok Build skill.
var agents = []*Agent{
	newAgent("agent", withProtocol("agent"), agentIndexText),
	newAgent("claude", sub("cardout"), claudeIndexText),
	newAgentWithBlock("codex", composedFiles("codex", "AGENTS.md", codexOverlay), codexIndexText, codexBlock),
	newAgent("grok", composedFiles("grok", "SKILL.md", grokOverlay), grokIndexText),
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
