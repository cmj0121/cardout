package auth_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

// consent runs the consent form with cookie and the fields of choice, and trades the code for an
// access token; the answer's status is the consent's when it does not redirect.
func consent(t *testing.T, e *uitest.Tok, cookie *http.Cookie, choice url.Values) (token string, status int) {
	t.Helper()
	form := authorizeQuery(oauthRedirect)
	form.Set("decision", "approve")
	for k, v := range choice {
		form[k] = v
	}
	rec := serveOAuth(e.H, oauthReq("POST", surface.OAuthAuthorize, form.Encode(), cookie, map[string]string{
		"Origin": uitest.SvcPublic, "Content-Type": "application/x-www-form-urlencoded",
	}))
	if rec.Code != http.StatusSeeOther {
		return "", rec.Code
	}
	u, _ := url.Parse(rec.Header().Get("Location"))
	rec = exchange(e.H, u.Query().Get("code"), oauthVerifier)
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &tok) != nil {
		t.Fatalf("token = %d %s", rec.Code, rec.Body)
	}
	return tok.AccessToken, http.StatusOK
}

// TestOAuthConsentChoosesScope: a member, not the owner, picks a workspace, repositories and
// access on the consent page, and the access token reaches only those.
func TestOAuthConsentChoosesScope(t *testing.T) {
	e := uitest.NewTok(t)
	q := authorizeQuery(oauthRedirect)

	rec := serveOAuth(e.H, oauthReq("GET", surface.OAuthAuthorize+"?"+q.Encode(), "", e.Hubot, nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "hubot") || !strings.Contains(body, `value="acme"`) ||
		!strings.Contains(body, `name="repo" value="`+e.R1+`"`) || !strings.Contains(body, `name="repo" value="`+e.R2+`"`) {
		t.Fatalf("hubot's consent page = %d %s", rec.Code, body)
	}
	q.Set("workspace", "acme")
	rec = serveOAuth(e.H, oauthReq("GET", surface.OAuthAuthorize+"?"+q.Encode(), "", e.Hubot, nil))
	if body := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(body, `name="workspace" value="acme"`) || strings.Contains(body, e.R1) {
		t.Fatalf("acme's consent page = %d %s", rec.Code, body)
	}
	q.Set("workspace", "nope")
	if rec := serveOAuth(e.H, oauthReq("GET", surface.OAuthAuthorize+"?"+q.Encode(), "", e.Hubot, nil)); rec.Code != http.StatusForbidden {
		t.Fatalf("a workspace hubot is not in = %d, want 403", rec.Code)
	}

	// one repository, read only
	tok, _ := consent(t, e, e.Hubot, url.Values{"workspace": {"default"}, "repos": {"some"}, "repo": {e.R1}, "access": {"read"}})
	w := e.MCP(t, tok)
	if list := uitest.Call[struct{ Cards []core.Card }](t, w, "card_list", map[string]any{}); len(list.Cards) != 1 || list.Cards[0].Key != e.K1 {
		t.Fatalf("card_list = %+v, want r1's card alone", list.Cards)
	}
	uitest.ToolError(t, w, "card_get", map[string]any{"key": e.K2}, "not_found")
	uitest.ToolError(t, w, "card_queue", map[string]any{"agent": "a", "key": e.K1}, "forbidden")

	// the member's own workspace acme, where they own every repository
	tok, _ = consent(t, e, e.Hubot, url.Values{"workspace": {"acme"}})
	w = e.MCP(t, tok)
	uitest.ToolError(t, w, "card_get", map[string]any{"key": e.K1}, "not_found")
	repo := uitest.Call[core.Repo](t, w, "repo_register", map[string]any{"agent": "a", "url": "https://github.com/acme/one"})
	if id, err := e.St.RepoWorkspace(context.Background(), repo.Hash); err != nil || id == core.DefaultWorkspace {
		t.Fatalf("repo_register put %s in workspace %d, %v; want acme", repo.Hash, id, err)
	}

	for _, bad := range []url.Values{
		{"workspace": {"nope"}},
		{"repos": {"some"}},
		{"repos": {"some"}, "repo": {"DEADBEEF"}},
		{"access": {"admin"}},
	} {
		if _, status := consent(t, e, e.Hubot, bad); status == http.StatusOK {
			t.Errorf("consent %v was accepted", bad)
		}
	}
	if _, status := consent(t, e, e.Other, url.Values{}); status != http.StatusUnauthorized {
		t.Errorf("consent by a non-member = %d, want 401", status)
	}
}

// TestRulesOnlyByManagers: only an owner's or admin's token sends rules; rules an agent sends
// never make a repository public; and the rules log records the token's member.
func TestRulesOnlyByManagers(t *testing.T) {
	type syncOut struct {
		Rules   core.Rules        `json:"rules"`
		Sources map[string]string `json:"sources"`
	}
	e := uitest.NewTok(t)
	ctx := context.Background()
	_, member := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"m","access":"write","allRepos":true}`)
	_, owner := e.Mint(t, e.Owner, "/api/v1/tokens", `{"name":"o","access":"write","allRepos":true}`)
	public := "version: 1\nseo:\n  visibility: public\nverify:\n  - make check\n"

	m := e.MCP(t, member)
	uitest.ToolError(t, m, "repo_sync", map[string]any{"agent": "a", "repo": e.R1, "rules_yaml": public}, "forbidden")
	uitest.ToolError(t, m, "repo_sync", map[string]any{"agent": "a", "repo": e.R1, "defaults_yaml": "verify:\n  - x\n"}, "forbidden")

	o := e.MCP(t, owner)
	synced := uitest.Call[syncOut](t, o, "repo_sync", map[string]any{"agent": "a", "repo": e.R1, "rules_yaml": public})
	if synced.Rules.Visibility != "private" || !slices.Equal(synced.Rules.Verify, []string{"make check"}) {
		t.Fatalf("owner's rules_yaml = %+v, want verify kept and private", synced.Rules)
	}
	synced = uitest.Call[syncOut](t, o, "repo_sync", map[string]any{"agent": "a", "repo": e.R1, "rules_yaml": "version: 1\n",
		"defaults_yaml": "version: 1\nseo:\n  visibility: public\n"})
	if synced.Rules.Visibility != "private" || synced.Sources["seo.visibility"] != core.FromBuiltIn {
		t.Fatalf("home defaults made it %s from %s, want private built-in", synced.Rules.Visibility, synced.Sources["seo.visibility"])
	}
	// a repository the default branch made public stays so under an agent's rules
	if _, _, err := e.St.SyncRules(ctx, e.R2, []byte(public), core.SourceRemote, core.System); err != nil {
		t.Fatal(err)
	}
	if _, r, err := e.St.SyncRules(ctx, e.R2, []byte(public), core.SourceAgent, core.Actor{Kind: "agent", Name: "a"}); err != nil || r.Visibility != "public" {
		t.Fatalf("agent rules over public = %+v, %v; want public kept", r, err)
	}

	db, err := sql.Open("sqlite", e.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var members []string
	rows, err := db.Query("SELECT actor_member FROM repo_rules_log WHERE repo = ? ORDER BY seq", e.R1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		members = append(members, s)
	}
	if len(members) == 0 || slices.ContainsFunc(members, func(s string) bool { return s != "octocat" }) {
		t.Fatalf("rules log members = %v, want uitest.Octocat on each change", members)
	}
}
