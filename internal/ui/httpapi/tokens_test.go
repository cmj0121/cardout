package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

func TestAgentTokensAPI(t *testing.T) {
	e := uitest.NewTok(t)
	tok, value := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true,"expiresInDays":7}`)
	if tok.Login != "hubot" || !tok.AllRepos || tok.Access != core.AccessWrite || !strings.HasPrefix(value, core.AgentTokenPrefix) {
		t.Fatalf("created %+v %q", tok, value)
	}
	rec := e.Board(t, e.Hubot, "GET", "/api/v1/tokens", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), value) || !strings.Contains(rec.Body.String(), `"name":"ci"`) {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	// another member sees and revokes only their own
	if rec := e.Board(t, e.Owner, "GET", "/api/v1/tokens", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("owner's list = %d %s", rec.Code, rec.Body)
	}
	id := strconv.FormatInt(tok.ID, 10)
	uitest.WantError(t, e.Board(t, e.Owner, "DELETE", "/api/v1/tokens/"+id, ""), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.Board(t, e.Hubot, "DELETE", "/api/v1/tokens/x", ""), http.StatusBadRequest, "invalid")
	for _, body := range []string{
		`{"name":"","access":"write","allRepos":true}`,
		`{"name":"a","access":"admin","allRepos":true}`,
		`{"name":"a","access":"read","allRepos":true,"expiresInDays":366}`,
		`{"name":"a","access":"read"}`,
		`{"name":"a","access":"read","allRepos":true,"scope":"x"}`,
	} {
		uitest.WantError(t, e.Board(t, e.Hubot, "POST", "/api/v1/tokens", body), http.StatusBadRequest, "invalid")
	}
	// hubot may not hand a token a repository he cannot reach
	e.Board(t, e.Owner, "DELETE", "/api/v1/grants?subject="+strconv.FormatInt(uitest.GhID("hubot"), 10)+"&repo="+e.R2, "")
	uitest.WantError(t, e.Board(t, e.Hubot, "POST", "/api/v1/tokens", `{"name":"a","access":"read","repos":["`+e.R2+`"]}`), http.StatusNotFound, "not_found")

	// only a person on the board manages tokens: not the static bearer, not an agent token
	uitest.WantError(t, e.Bearer(t, uitest.SvcToken, "GET", "/api/v1/tokens", ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, value, "POST", "/api/v1/tokens", `{"name":"b","access":"read","allRepos":true}`), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, value, "DELETE", "/api/v1/tokens/"+id, ""), http.StatusConflict, "forbidden")

	if rec := e.Bearer(t, value, "GET", "/api/v1/repos", ""); rec.Code != http.StatusOK {
		t.Fatalf("token before revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := e.Board(t, e.Hubot, "DELETE", "/api/v1/tokens/"+id, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := e.Bearer(t, value, "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token = %d %s, want 401", rec.Code, rec.Body)
	}
}

// TestAgentTokenIsNotASession: an agent token is no session cookie, and a session's value is
// no bearer credential; both answer 401. An agent token reaches MCP and the skill, not metrics.
func TestAgentTokenIsNotASession(t *testing.T) {
	e := uitest.NewTok(t)
	_, value := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	asCookie := &http.Cookie{Name: auth.SessionCookie, Value: value}
	if rec := e.Board(t, asCookie, "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("agent token as a cookie = %d %s, want 401", rec.Code, rec.Body)
	}
	if rec := e.Board(t, asCookie, "GET", "/api/v1/session", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"user":null`) {
		t.Fatalf("agent token as a cookie signs in: %d %s", rec.Code, rec.Body)
	}
	for _, s := range []*http.Cookie{e.Hubot, e.Owner} {
		if rec := e.Bearer(t, s.Value, "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("session as a bearer = %d %s, want 401", rec.Code, rec.Body)
		}
	}
	if rec := e.Bearer(t, value, "GET", "/metrics", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("agent token on metrics = %d, want 403", rec.Code)
	}
	if rec := e.Bearer(t, value, "GET", "/skill/", ""); rec.Code != http.StatusOK {
		t.Fatalf("agent token on the skill = %d, want 200", rec.Code)
	}
	if rec := e.Bearer(t, core.AgentTokenPrefix+"forged", "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("forged token = %d, want 401", rec.Code)
	}
}

// TestAgentTokenScope: a token reaches its own workspace alone, the repositories both it and
// its member reach, with the lesser access of the two, read again on every request.
func TestAgentTokenScope(t *testing.T) {
	e := uitest.NewTok(t)
	_, all := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	_, reader := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ro","access":"read","allRepos":true}`)
	_, only2 := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"two","access":"write","repos":["`+e.R2+`"]}`)
	card := `{"type":"task","subject":"by token"}`

	// what each sees
	for token, want := range map[string]int{all: 2, reader: 2, only2: 1} {
		rec := e.Bearer(t, token, "GET", "/api/v1/repos", "")
		var repos []core.Repo
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &repos) != nil || len(repos) != want {
			t.Fatalf("repos = %d %s, want %d", rec.Code, rec.Body, want)
		}
	}
	uitest.WantError(t, e.Bearer(t, only2, "GET", "/api/v1/cards/"+e.K1, ""), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.Bearer(t, only2, "GET", "/api/v1/repos/"+e.R1+"/cards", ""), http.StatusNotFound, "not_found")
	// another workspace of the member answers as missing, and is not listed
	if rec := e.Bearer(t, all, "GET", "/api/v1/workspaces", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "acme") {
		t.Fatalf("token's workspaces = %d %s, want default alone", rec.Code, rec.Body)
	}
	uitest.WantError(t, e.Bearer(t, all, "GET", "/api/v1/w/acme/repos", ""), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.Bearer(t, all, "GET", "/api/v1/w/nope/repos", ""), http.StatusNotFound, "not_found")

	// writes: a read token never; a write token where its member may write
	uitest.WantError(t, e.Bearer(t, reader, "POST", "/api/v1/repos/"+e.R1+"/cards", card), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, all, "POST", "/api/v1/repos/"+e.R2+"/cards", card), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, only2, "POST", "/api/v1/repos/"+e.R2+"/cards", card), http.StatusConflict, "forbidden")
	rec := e.Bearer(t, all, "POST", "/api/v1/repos/"+e.R1+"/cards", card)
	c := uitest.Created[core.Card](t, rec)
	if got := c.Activity[0].Actor; got.Name != "ci" || got.Member != "hubot" {
		t.Fatalf("the token's event actor = %+v, want hubot / ci", got)
	}
	uitest.WantError(t, e.Bearer(t, all, "PATCH", "/api/v1/repos/"+e.R1, `{"name":"x"}`), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, all, "GET", "/api/v1/members", ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, all, "POST", "/api/v1/workspaces", `{"slug":"mine"}`), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, all, "POST", "/api/v1/repos", `{"url":"https://example.invalid/o/three"}`), http.StatusConflict, "forbidden")

	// a grant taken back is gone from the token's next request
	e.Board(t, e.Owner, "DELETE", "/api/v1/grants?subject="+strconv.FormatInt(uitest.GhID("hubot"), 10)+"&repo="+e.R1, "")
	uitest.WantError(t, e.Bearer(t, all, "GET", "/api/v1/repos/"+e.R1+"/cards", ""), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.Bearer(t, all, "POST", "/api/v1/repos/"+e.R1+"/cards", card), http.StatusNotFound, "not_found")

	// a member removed takes their tokens along
	if rec := e.Board(t, e.Owner, "DELETE", "/api/v1/members/"+strconv.FormatInt(uitest.GhID("hubot"), 10), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	for _, token := range []string{all, reader, only2} {
		if rec := e.Bearer(t, token, "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("a removed member's token = %d, want 401", rec.Code)
		}
	}
}

// TestOwnerAgentTokenManages: an owner's token reaches what the owner does, a one-repo token
// only that repository and never its setup; the static CARDOUT_TOKEN still reaches every
// repository.
func TestOwnerAgentTokenManages(t *testing.T) {
	e := uitest.NewTok(t)
	_, owner := e.Mint(t, e.Owner, "/api/v1/tokens", `{"name":"admin","access":"write","allRepos":true}`)
	// renaming stays a board action, whatever the token
	rec := e.Bearer(t, owner, "PATCH", "/api/v1/repos/"+e.R1, `{"name":"renamed"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "person on the board") {
		t.Fatalf("owner token rename = %d %s", rec.Code, rec.Body)
	}
	if rec := e.Bearer(t, owner, "POST", "/api/v1/repos/"+e.R2+"/cards", `{"type":"task","subject":"x"}`); rec.Code != http.StatusCreated {
		t.Fatalf("owner token writes = %d %s", rec.Code, rec.Body)
	}
	_, part := e.Mint(t, e.Owner, "/api/v1/tokens", `{"name":"part","access":"write","repos":["`+e.R1+`"]}`)
	rec = e.Bearer(t, part, "PATCH", "/api/v1/repos/"+e.R1, `{"name":"again"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "only an owner or admin") {
		t.Fatalf("one-repo token rename = %d %s", rec.Code, rec.Body)
	}
	if rec := e.Bearer(t, part, "POST", "/api/v1/repos/"+e.R1+"/cards", `{"type":"task","subject":"x"}`); rec.Code != http.StatusCreated {
		t.Fatalf("owner's one-repo token writes = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, e.Bearer(t, part, "POST", "/api/v1/repos/"+e.R2+"/cards", `{"type":"task","subject":"x"}`), http.StatusNotFound, "not_found")

	rec = e.Bearer(t, uitest.SvcToken, "GET", "/api/v1/repos", "")
	var repos []core.Repo
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &repos) != nil || len(repos) != 2 {
		t.Fatalf("CARDOUT_TOKEN repos = %d %s", rec.Code, rec.Body)
	}
	if rec := e.Bearer(t, uitest.SvcToken, "POST", "/api/v1/repos/"+e.R2+"/cards", `{"type":"task","subject":"x"}`); rec.Code != http.StatusCreated {
		t.Fatalf("CARDOUT_TOKEN writes = %d %s", rec.Code, rec.Body)
	}
}

// TestAgentTokenOverMCP: MCP tool calls are held to the token as the API is, and record the member.
// cardList is what card_list answers.
type cardList struct {
	Cards []core.Card `json:"cards"`
}

func TestAgentTokenOverMCP(t *testing.T) {
	e := uitest.NewTok(t)
	_, all := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	_, reader := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ro","access":"read","repos":["`+e.R1+`"]}`)

	w := e.MCP(t, all)
	list := uitest.Call[cardList](t, w, "card_list", map[string]any{})
	if len(list.Cards) != 2 {
		t.Fatalf("card_list = %+v, want both repos' cards", list.Cards)
	}
	filed := uitest.Call[core.Card](t, w, "card_file", map[string]any{"agent": "claude-1", "repo": e.R1, "type": "task", "subject": "via mcp"})
	got := uitest.Call[core.Card](t, w, "card_get", map[string]any{"key": filed.Key})
	if a := got.Activity[0].Actor; a.Kind != "agent" || a.Name != "claude-1" || a.Member != "hubot" {
		t.Fatalf("card_file actor = %+v, want hubot / claude-1", a)
	}
	uitest.ToolError(t, w, "card_file", map[string]any{"agent": "claude-1", "repo": e.R2, "type": "task", "subject": "x"}, "forbidden")
	uitest.ToolError(t, w, "card_queue", map[string]any{"agent": "claude-1", "key": e.K2}, "forbidden")
	uitest.ToolError(t, w, "repo_register", map[string]any{"agent": "claude-1", "url": "https://example.invalid/o/x"}, "forbidden")
	uitest.ToolError(t, w, "card_file", map[string]any{"agent": "claude-1", "repo": "DEADBEEF", "type": "task", "subject": "x"}, "not_found")

	r := e.MCP(t, reader)
	if list := uitest.Call[cardList](t, r, "card_list", map[string]any{}); len(list.Cards) != 2 || list.Cards[0].Repo != e.R1 {
		t.Fatalf("read token card_list = %+v, want r1's cards only", list.Cards)
	}
	uitest.ToolError(t, r, "card_get", map[string]any{"key": e.K2}, "not_found")
	uitest.ToolError(t, r, "card_queue", map[string]any{"agent": "claude-1", "key": e.K1}, "forbidden")

	// CARDOUT_TOKEN keeps the default workspace's every repository over MCP
	s := e.MCP(t, uitest.SvcToken)
	if list := uitest.Call[cardList](t, s, "card_list", map[string]any{}); len(list.Cards) != 3 {
		t.Fatalf("CARDOUT_TOKEN card_list = %d cards, want 3", len(list.Cards))
	}
}

// TestAgentTokenIsNotAPerson: on the API an agent token acts for its member as a script, never
// as the person: closing merged cards, filing a tree queued and closing a merged card are a
// person's alone, and a card it queues counts as an agent's queue, which card_wait's
// queued_by human leaves out.
func TestAgentTokenIsNotAPerson(t *testing.T) {
	e := uitest.NewTok(t)
	_, value := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)

	uitest.WantError(t, e.Bearer(t, value, "POST", "/api/v1/repos/"+e.R1+"/merged/close", `{}`), http.StatusConflict, "forbidden")

	story := uitest.Created[core.Card](t, e.Bearer(t, value, "POST", "/api/v1/repos/"+e.R1+"/cards", `{"type":"story","subject":"goal"}`))
	tree := `{"roots":[{"type":"task","subject":"t","summary":"s","ac":["a"]}],"queue":true}`
	uitest.WantError(t, e.Bearer(t, value, "POST", "/api/v1/cards/"+story.Key+"/tree", tree), http.StatusConflict, "forbidden")

	task := uitest.Created[core.Card](t, e.Bearer(t, value, "POST", "/api/v1/repos/"+e.R1+"/cards", `{"type":"task","subject":"q"}`))
	if rec := e.Bearer(t, value, "POST", "/api/v1/cards/"+task.Key+"/queue", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("token queue = %d %s", rec.Code, rec.Body)
	}
	rec := e.Bearer(t, value, "GET", "/api/v1/cards/"+task.Key, "")
	var got core.Card
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.LastQueue == nil {
		t.Fatalf("card = %d %s", rec.Code, rec.Body)
	}
	if got.LastQueue.Actor.Kind != "agent" || got.LastQueue.Actor.Name != "ci" {
		t.Fatalf("the token's queue actor = %+v, want the agent ci", got.LastQueue.Actor)
	}
	queued := got.Activity[len(got.Activity)-1].Actor
	if queued.Kind != "agent" || queued.Member != "hubot" {
		t.Fatalf("the token's queue event actor = %+v, want agent ci of hubot", queued)
	}

	apptest.ExecAt(t, e.Path, "UPDATE cards SET status = 'merged' WHERE key = ?", e.K1)
	uitest.WantError(t, e.Bearer(t, value, "POST", "/api/v1/cards/"+e.K1+"/close", `{"text":"done"}`), http.StatusConflict, "forbidden")
	// the person still may
	if rec := e.Board(t, e.Owner, "POST", "/api/v1/cards/"+e.K1+"/close", `{"text":"done"}`); rec.Code != http.StatusOK {
		t.Fatalf("owner close of a merged card = %d %s", rec.Code, rec.Body)
	}
}
