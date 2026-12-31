package mcpapi_test

import (
	"net/http"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/mcpapi"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// TestAgentTokenScopesToolCalls: a tool call is held to the agent token it came with: a read
// token calls only the tools that change nothing, a member's write token changes only the
// repositories both it and its member may write, a token limited to some repositories does not
// see the others, and only a manager's token for every repository registers one.
func TestAgentTokenScopesToolCalls(t *testing.T) {
	e := uitest.NewTok(t)
	_, read := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"reader","access":"read","allRepos":true}`)
	_, write := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"writer","access":"write","allRepos":true}`)
	_, one := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"one","access":"write","repos":["`+e.R1+`"]}`)
	_, owner := e.Mint(t, e.Owner, "/api/v1/tokens", `{"name":"boss","access":"write","allRepos":true}`)
	queue := func(key string) map[string]any { return map[string]any{"agent": "bot", "key": key} }

	sess := e.MCP(t, read)
	if c := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": e.K2}); c.Key != e.K2 {
		t.Fatalf("card_get with a read token = %+v", c)
	}
	uitest.ToolError(t, sess, "card_queue", queue(e.K1), "forbidden: this agent token only reads")

	sess = e.MCP(t, write)
	if out := uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", queue(e.K1)); len(out.Cards) != 1 || out.Cards[0].Status != "queued" {
		t.Fatalf("card_queue on the repo granted write = %+v", out)
	}
	uitest.ToolError(t, sess, "card_queue", queue(e.K2), "forbidden: read-only access to repository "+e.R2)
	uitest.ToolError(t, sess, "card_file", map[string]any{"agent": "bot", "repo": e.R2, "type": "task", "subject": "x"},
		"forbidden: read-only access to repository "+e.R2)
	uitest.ToolError(t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://github.com/o/three"},
		"forbidden: only an owner's or admin's agent token for every repository can register one")

	sess = e.MCP(t, one)
	uitest.Call[mcpapi.CardsOut](t, sess, "card_unqueue", queue(e.K1))
	uitest.ToolError(t, sess, "card_queue", queue(e.K2), "not_found: ")
	uitest.CallFail(t, sess, "card_get", map[string]any{"key": e.K2}, "not_found")

	sess = e.MCP(t, owner)
	if r := uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://github.com/o/three"}); r.Hash == "" {
		t.Fatalf("repo_register with the owner's token = %+v", r)
	}
	if out := uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", queue(e.K2)); len(out.Cards) != 1 {
		t.Fatalf("card_queue with the owner's token = %+v", out)
	}
}

// TestMCPStreamRefusedWhileDraining: once the drain begins a new stream (GET) answers 503, while
// tool calls (POST) keep working.
func TestMCPStreamRefusedWhileDraining(t *testing.T) {
	d := &reqctx.Drain{}
	srv := uitest.MCPServerOn(t, apptest.OpenStore(t), server.WithDrain(d))
	sess := uitest.MCPSession(t, srv.URL)
	d.Start()
	resp := uitest.MCPDo(t, http.DefaultClient, http.MethodGet, srv.URL, "", sess.ID(), "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("GET /mcp while draining = %d, want 503", resp.StatusCode)
	}
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
}

// TestMCPOtherWorkspaceNotFound: a token of workspace acme finds none of the default workspace's
// keys or hashes with any tool, and a read token may call no tool that writes.
func TestMCPOtherWorkspaceNotFound(t *testing.T) {
	e := uitest.NewTok(t)
	_, acme := e.Mint(t, e.Hubot, "/api/v1/w/acme/tokens", `{"name":"acme","access":"write","allRepos":true}`)
	_, reader := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ro","access":"read","allRepos":true}`)
	byKey := func(extra ...any) map[string]any {
		m := map[string]any{"agent": "a", "key": e.K1, "pick_token": "x"}
		for i := 0; i+1 < len(extra); i += 2 {
			m[extra[i].(string)] = extra[i+1]
		}
		return m
	}
	calls := map[string]map[string]any{
		"repo_sync":      {"agent": "a", "repo": e.R1},
		"repo_rules":     {"repo": e.R1},
		"run_report":     {"agent": "a", "repo": e.R1, "reason": "done"},
		"card_list":      {"repos": []string{e.R1}},
		"card_get":       {"key": e.K1},
		"card_tree":      {"key": e.K1},
		"card_file":      {"agent": "a", "repo": e.R1, "type": "task", "subject": "x"},
		"card_file_tree": {"agent": "a", "repo": e.R1, "root": map[string]any{"type": "task", "subject": "x"}},
		"card_pick":      {"agent": "a", "key": e.K1},
		"card_queue":     {"agent": "a", "key": e.K1},
		"card_convert":   {"agent": "a", "key": e.K1, "type": "bug", "dry_run": true},
		"card_edit":      {"agent": "a", "key": e.K1, "subject": "x"},
		"card_unqueue":   {"agent": "a", "key": e.K1},
		"card_wait":      {"repo": e.R1, "timeout_seconds": 1},
		"card_release":   byKey(),
		"card_renew":     byKey(),
		"card_status":    byKey("to", "planning", "text", "x"),
		"card_link":      byKey("branch", "b"),
		"card_comment":   byKey("text", "x"),
		"card_fail":      byKey("text", "x"),
		"card_pass":      byKey("text", "x"),
		"card_block":     byKey("text", "x"),
		"card_close":     byKey("text", "x"),
	}
	other := e.MCP(t, acme)
	for name, args := range calls {
		uitest.ToolError(t, other, name, args, "not_found")
	}
	uitest.ToolError(t, other, "card_get", map[string]any{"key": "CO-1", "repo": e.R1}, "not_found")
	uitest.ToolError(t, other, "card_wait", map[string]any{"repo": e.R1, "timeout_seconds": 1, "goals": true}, "not_found")

	read := e.MCP(t, reader)
	calls["repo_register"] = map[string]any{"agent": "a", "url": "https://github.com/o/x"}
	for name, args := range calls {
		if !mcpapi.ReadTools[name] {
			uitest.ToolError(t, read, name, args, "forbidden")
		}
	}
}
