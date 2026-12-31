package httpapi_test

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// readOnlyEnv is newTokEnv with the default workspace, which holds 2 repositories and 2
// members, on a plan of 1 repository and turned read only, and an owner's agent token that
// writes every repository.
func readOnlyEnv(t *testing.T) (*uitest.Tok, string) {
	t.Helper()
	e := uitest.NewTok(t)
	_, value := e.Mint(t, e.Owner, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	ctx := context.Background()
	if _, err := e.St.SetPlan(ctx, core.Plan{Name: "solo", MaxRepos: new(1)}); err != nil {
		t.Fatal(err)
	}
	if wp, err := e.St.AssignPlan(ctx, "", "solo"); err != nil || wp.State != core.StateGrace {
		t.Fatalf("assign = %+v, %v", wp, err)
	}
	setState(t, e, core.StateReadOnly)
	return e, value
}

// setState sets the default workspace's state, as the grace period's end would (see the store's
// TestGraceThenReadOnly for the clock).
func setState(t *testing.T, e *uitest.Tok, state string) {
	t.Helper()
	db, err := sql.Open("sqlite", e.Path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE workspaces SET state = ? WHERE id = 1", state); err != nil {
		t.Fatal(err)
	}
}

func boardState(t *testing.T, e *uitest.Tok) string {
	t.Helper()
	return planOf(t, e.Board(t, e.Owner, "GET", "/api/v1/plan", "")).State
}

// TestReadOnlyAPI: in a read-only workspace every write of the API answers 423 read_only, reads
// go on, and an owner may still refresh (the merge check), remove members and repositories;
// back within the plan it is ok at once.
func TestReadOnlyAPI(t *testing.T) {
	e, _ := readOnlyEnv(t)
	r, k := e.R1, e.K1
	hubot := strconv.FormatInt(uitest.GhID("hubot"), 10)
	for _, w := range []struct{ method, path, body string }{
		{"POST", "/api/v1/repos", `{"url":"https://github.com/o/three"}`},
		{"PATCH", "/api/v1/repos/" + r, `{"name":"renamed"}`},
		{"POST", "/api/v1/repos/" + r + "/cards", `{"type":"task","subject":"x"}`},
		{"POST", "/api/v1/repos/" + r + "/merged/close", `{}`},
		{"PATCH", "/api/v1/cards/" + k, `{"subject":"x"}`},
		{"POST", "/api/v1/cards/" + k + "/move", `{"before":"` + e.K1 + `"}`},
		{"POST", "/api/v1/cards/" + k + "/comments", `{"text":"hi"}`},
		{"POST", "/api/v1/cards/" + k + "/close", `{"text":"done"}`},
		{"POST", "/api/v1/cards/" + k + "/unblock", `{"to":"initial","text":"go"}`},
		{"POST", "/api/v1/cards/" + k + "/queue", `{}`},
		{"POST", "/api/v1/cards/" + k + "/unqueue", `{}`},
		{"PATCH", "/api/v1/members/" + hubot, `{"role":"admin"}`},
		{"PUT", "/api/v1/grants", `{"subjectKind":"member","subject":"` + hubot + `","repo":"` + r + `","access":"read"}`},
		{"DELETE", "/api/v1/grants?subjectKind=member&subject=" + hubot + "&repo=" + r, ""},
		{"POST", "/api/v1/tokens", `{"name":"more","access":"read","allRepos":true}`},
	} {
		t.Run(w.method+" "+w.path, func(t *testing.T) {
			uitest.WantError(t, e.Board(t, e.Owner, w.method, w.path, w.body), http.StatusLocked, "read_only")
		})
	}

	// reads go on
	if rec := e.Board(t, e.Owner, "GET", "/api/v1/repos/"+r+"/cards", ""); rec.Code != http.StatusOK {
		t.Fatalf("list cards = %d %s", rec.Code, rec.Body)
	}
	if rec := e.Board(t, e.Owner, "GET", "/api/v1/cards/"+k, ""); rec.Code != http.StatusOK {
		t.Fatalf("get card = %d %s", rec.Code, rec.Body)
	}
	// the merge check still runs when a person refreshes
	if rec := e.Board(t, e.Owner, "POST", "/api/v1/repos/"+r+"/refresh", ""); rec.Code != http.StatusOK {
		t.Fatalf("refresh = %d %s", rec.Code, rec.Body)
	}
	// an owner removes a member, still over the plan, and a repository, back within it
	if rec := e.Board(t, e.Owner, "DELETE", "/api/v1/members/"+hubot, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove member = %d %s", rec.Code, rec.Body)
	}
	if s := boardState(t, e); s != core.StateReadOnly {
		t.Fatalf("state = %s", s)
	}
	if rec := e.Board(t, e.Owner, "DELETE", "/api/v1/repos/"+e.R2, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete repo = %d %s", rec.Code, rec.Body)
	}
	if s := boardState(t, e); s != core.StateOK {
		t.Fatalf("state = %s", s)
	}
	if rec := e.Board(t, e.Owner, "POST", "/api/v1/cards/"+k+"/comments", `{"text":"hi"}`); rec.Code != http.StatusOK {
		t.Fatalf("comment = %d %s", rec.Code, rec.Body)
	}
}

// TestReadOnlyAdminUpgrade: a CardOut admin putting a read-only workspace on a larger plan makes
// it writable at once.
func TestReadOnlyAdminUpgrade(t *testing.T) {
	e, _ := readOnlyEnv(t)
	wp := planOf(t, e.Board(t, e.Owner, "PUT", "/api/v1/admin/w/default/plan", `{"plan":"unlimited"}`))
	if wp.State != core.StateOK || wp.GraceUntil != nil {
		t.Fatalf("upgrade = %+v", wp)
	}
	if rec := e.Board(t, e.Owner, "POST", "/api/v1/cards/"+e.K1+"/comments", `{"text":"hi"}`); rec.Code != http.StatusOK {
		t.Fatalf("comment = %d %s", rec.Code, rec.Body)
	}
}

// TestReadOnlyMCP: every MCP tool that writes answers read_only, card_pick included; the reads
// go on.
func TestReadOnlyMCP(t *testing.T) {
	e, value := readOnlyEnv(t)
	sess := e.MCP(t, value)
	const agent = "claude"
	r, k := e.R1, e.K1
	holder := map[string]any{"agent": agent, "key": k, "pick_token": "nope", "text": "x"}
	for name, args := range map[string]map[string]any{
		"repo_register":  {"agent": agent, "url": "https://example.invalid/o/three"},
		"run_report":     {"agent": agent, "repo": r, "run": "r", "reason": "done", "text": "t"},
		"card_file":      {"agent": agent, "repo": r, "type": "task", "subject": "x"},
		"card_file_tree": {"agent": agent, "repo": r, "root": map[string]any{"type": "task", "subject": "x"}},
		"card_queue":     {"agent": agent, "key": k},
		"card_convert":   {"agent": agent, "key": k, "type": "bug", "dry_run": true},
		"card_edit":      {"agent": agent, "key": k, "subject": "x"}, // refused before anyone is asked
		"card_unqueue":   {"agent": agent, "key": k},
		"card_pick":      {"agent": agent, "key": k},
		"card_status":    {"agent": agent, "key": k, "pick_token": "nope", "to": "planning", "text": "x"},
		"card_comment":   holder,
		"card_link":      {"agent": agent, "key": k, "pick_token": "nope", "branch": "b"},
		"card_renew":     {"agent": agent, "key": k, "pick_token": "nope"},
		"card_pass":      holder,
		"card_fail":      holder,
		"card_block":     holder,
		"card_close":     holder,
		"card_release":   holder,
	} {
		t.Run(name, func(t *testing.T) { uitest.ToolError(t, sess, name, args, "read_only: ") })
	}
	uitest.ToolError(t, sess, "card_comment", map[string]any{"agent": agent, "key": k, "text": "a reply"}, "read_only: ")
	// agent-sent rules are a write too
	uitest.ToolError(t, sess, "repo_sync", map[string]any{"agent": agent, "repo": r, "defaults_yaml": "version: 1\n"}, "read_only: ")

	for name, args := range map[string]map[string]any{
		"card_get":   {"key": k},
		"card_list":  {"repos": []string{r}},
		"card_tree":  {"key": k},
		"repo_rules": {"repo": r},
	} {
		if res := uitest.CallTool(t, sess, name, args); res.IsError {
			t.Errorf("%s = %s", name, uitest.ResultText(res))
		}
	}
}
