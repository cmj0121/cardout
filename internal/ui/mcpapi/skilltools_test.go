package mcpapi_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/skill"
)

func TestMCPSkillVersion(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	if got := uitest.Call[mcpapi.SkillVersionOut](t, sess, "skill_version", map[string]any{}); got.Version != skill.Default().Version() {
		t.Errorf("skill_version = %q, want %q", got.Version, skill.Default().Version())
	}
}

func TestMCPSkillInstall(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	got := uitest.Call[mcpapi.SkillInstallOut](t, sess, "skill_install", map[string]any{})
	if got.Version != skill.Default().Version() || got.Command != skill.Default().InstallCommand() || !slices.Equal(got.Files, skill.Default().InstallFiles()) {
		t.Fatalf("skill_install = {%q, %v, %d bytes}, want the embedded skill", got.Version, got.Files, len(got.Command))
	}
	if got.Files[len(got.Files)-1] != skill.VersionFile {
		t.Errorf("files = %v, want %s last", got.Files, skill.VersionFile)
	}
}

func TestMCPSkillToolsTakeAnAgent(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	for _, a := range skill.Agents() {
		if got := uitest.Call[mcpapi.SkillVersionOut](t, sess, "skill_version", map[string]any{"agent": a.Name}); got.Version != a.Version() {
			t.Errorf("skill_version %s = %q, want %q", a.Name, got.Version, a.Version())
		}
		got := uitest.Call[mcpapi.SkillInstallOut](t, sess, "skill_install", map[string]any{"agent": a.Name})
		if got.Version != a.Version() || got.Command != a.InstallCommand() || !slices.Equal(got.Files, a.InstallFiles()) {
			t.Errorf("skill_install %s = {%q, %v}, want its own skill", a.Name, got.Version, got.Files)
		}
	}
	// No agent is the default agent, exactly as before the parameter.
	def := uitest.Call[mcpapi.SkillInstallOut](t, sess, "skill_install", map[string]any{})
	named := uitest.Call[mcpapi.SkillInstallOut](t, sess, "skill_install", map[string]any{"agent": skill.DefaultAgent})
	if def.Version != named.Version || def.Command != named.Command || !slices.Equal(def.Files, named.Files) {
		t.Errorf("skill_install without agent differs from agent %s", skill.DefaultAgent)
	}
	for _, name := range []string{"skill_version", "skill_install"} {
		res := uitest.CallTool(t, sess, name, map[string]any{"agent": "nope"})
		if !res.IsError || !strings.HasPrefix(uitest.ResultText(res), "invalid: agent must be one of: "+strings.Join(skill.AgentNames(), ", ")) {
			t.Errorf("%s agent nope: isError = %v, text = %q", name, res.IsError, uitest.ResultText(res))
		}
	}
}

// TestMCPSkillToolsServeGrok: skill_version and skill_install with agent grok answer Grok's own skill, whose command
// writes only its SKILL.md, the shared protocol and VERSION.
func TestMCPSkillToolsServeGrok(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	grok, ok := skill.Lookup("grok")
	if !ok {
		t.Fatal("no grok agent")
	}
	if got := uitest.Call[mcpapi.SkillVersionOut](t, sess, "skill_version", map[string]any{"agent": "grok"}); got.Version != grok.Version() ||
		got.Version == skill.Default().Version() {
		t.Errorf("skill_version grok = %q, want its own %q", got.Version, grok.Version())
	}
	got := uitest.Call[mcpapi.SkillInstallOut](t, sess, "skill_install", map[string]any{"agent": "grok"})
	if want := []string{"SKILL.md", skill.ProtocolFile, skill.VersionFile}; !slices.Equal(got.Files, want) {
		t.Errorf("skill_install grok files = %v, want %v", got.Files, want)
	}
	if !strings.Contains(got.Command, "cat > 'SKILL.md' <<'") || strings.Contains(got.Command, "AGENTS.md' <<'") {
		t.Errorf("skill_install grok command does not write SKILL.md alone:\n%s", got.Command)
	}
}

// TestMCPSkillToolsServeCodex: skill_version and skill_install with agent codex answer Codex's own instructions,
// whose command writes its AGENTS.md, the shared protocol and VERSION, then keeps the CardOut block.
func TestMCPSkillToolsServeCodex(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	codex, ok := skill.Lookup("codex")
	if !ok {
		t.Fatal("no codex agent")
	}
	if got := uitest.Call[mcpapi.SkillVersionOut](t, sess, "skill_version", map[string]any{"agent": "codex"}); got.Version != codex.Version() ||
		got.Version == skill.Default().Version() {
		t.Errorf("skill_version codex = %q, want its own %q", got.Version, codex.Version())
	}
	got := uitest.Call[mcpapi.SkillInstallOut](t, sess, "skill_install", map[string]any{"agent": "codex"})
	if want := []string{"AGENTS.md", skill.ProtocolFile, skill.VersionFile}; !slices.Equal(got.Files, want) {
		t.Errorf("skill_install codex files = %v, want %v", got.Files, want)
	}
	if got.Command != codex.InstallCommand() || !strings.Contains(got.Command, "cat > 'AGENTS.md' <<'") ||
		!strings.Contains(got.Command, `CARDOUT_AGENTS_MD:-../AGENTS.md`) {
		t.Errorf("skill_install codex command does not write AGENTS.md and the block:\n%s", got.Command)
	}
}
