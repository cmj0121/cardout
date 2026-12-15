package mcpapi_test

import (
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// TestRegisterAlerts: a repository repo_register adds tells the admins once, naming the agent and
// the member whose token it used; a refused one tells them nothing.
func TestRegisterAlerts(t *testing.T) {
	a := uitest.NewAlerts(t)
	e := uitest.NewTok(t, server.WithAlerts(a.N))
	_, token := e.Mint(t, e.Hubot, "/api/v1/w/acme/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	sess := e.MCP(t, token)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "claude", "url": "https://github.com/o/three"})
	uitest.CallFail(t, sess, "repo_register", map[string]any{"agent": "claude", "url": "https://github.com/o/three"}, string(core.Conflict))
	want := []string{`New repository in workspace "acme" by "claude (hubot)": "o/three"`}
	if got := a.Sent(t); !slices.Equal(got, want) {
		t.Fatalf("alerts = %q, want %q", got, want)
	}
}
