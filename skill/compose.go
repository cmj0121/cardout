// Builds an agent's files from the agent-neutral template, its overlay and the shared protocol.

package skill

import (
	_ "embed"
	"fmt"
	"io/fs"
	"strings"
	"testing/fstest"
)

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
