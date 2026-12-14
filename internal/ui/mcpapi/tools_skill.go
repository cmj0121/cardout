// The skill tools: skill_version and skill_install.

package mcpapi

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/skill"
)

type skillIn struct {
	Agent string `json:"agent,omitempty" jsonschema:"the agent whose skill to read, such as claude, agent (the agent-neutral AGENTS.md template), codex (Codex CLI) or grok (Grok Build); empty is claude, the skill at /skill/cardout/; an unknown agent is invalid"`
}

// skillAgent returns the agent named name (empty is the default), or invalid naming every agent the server serves.
func skillAgent(name string) (*skill.Agent, error) {
	a, ok := skill.Lookup(name)
	if !ok {
		return nil, reqctx.Invalid("agent must be one of: " + strings.Join(skill.AgentNames(), ", "))
	}
	return a, nil
}

type skillVersionOut struct {
	Version string `json:"version" jsonschema:"version of the skill this server serves at /skill/; compare it with the installed skill's VERSION file"`
}

type skillInstallOut struct {
	Version string   `json:"version" jsonschema:"version of the skill the command installs; the same as skill_version"`
	Files   []string `json:"files" jsonschema:"every file the command writes, relative to the skill's directory, VERSION last"`
	Command string   `json:"command" jsonschema:"one sh script; run it from the skill's directory (cd <dir> && <command>) to write every skill file and VERSION; it carries no credential"`
}

// skillTools registers the tools that read the skill this server serves.
func (m *mcpTools) skillTools(s *mcp.Server) {
	addTool(s, m, "skill_version", "Read the version of the CardOut skill this server serves for an agent (default claude); an installed skill whose VERSION differs is out of date.",
		func(_ context.Context, in skillIn) (skillVersionOut, error) {
			a, err := skillAgent(in.Agent)
			if err != nil {
				return skillVersionOut{}, err
			}
			return skillVersionOut{Version: a.Version()}, nil
		})
	addTool(s, m, "skill_install", "Read the command that installs or updates the CardOut skill this server serves for an agent (default claude): one sh script, run from the skill's directory, that writes every skill file and VERSION; it needs no token.",
		func(_ context.Context, in skillIn) (skillInstallOut, error) {
			a, err := skillAgent(in.Agent)
			if err != nil {
				return skillInstallOut{}, err
			}
			return skillInstallOut{Version: a.Version(), Files: a.InstallFiles(), Command: a.InstallCommand()}, nil
		})
}
