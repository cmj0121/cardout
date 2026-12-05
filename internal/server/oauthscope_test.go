package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/store"
)

// consent runs the consent form with cookie and the fields of choice, and trades the code for an
// access token; the answer's status is the consent's when it does not redirect.
func (e *tokEnv) consent(t *testing.T, cookie *http.Cookie, choice url.Values) (token string, status int) {
	t.Helper()
	form := authorizeQuery(oauthRedirect)
	form.Set("decision", "approve")
	for k, v := range choice {
		form[k] = v
	}
	rec := serveOAuth(e.h, oauthReq("POST", oauthAuthorizePath, form.Encode(), cookie, map[string]string{
		"Origin": svcPublic, "Content-Type": "application/x-www-form-urlencoded",
	}))
	if rec.Code != http.StatusSeeOther {
		return "", rec.Code
	}
	u, _ := url.Parse(rec.Header().Get("Location"))
	rec = exchange(e.h, u.Query().Get("code"), oauthVerifier)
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
	e := newTokEnv(t)
	q := authorizeQuery(oauthRedirect)

	rec := serveOAuth(e.h, oauthReq("GET", oauthAuthorizePath+"?"+q.Encode(), "", e.hubot, nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "hubot") || !strings.Contains(body, `value="acme"`) ||
		!strings.Contains(body, `name="repo" value="`+e.r1+`"`) || !strings.Contains(body, `name="repo" value="`+e.r2+`"`) {
		t.Fatalf("hubot's consent page = %d %s", rec.Code, body)
	}
	q.Set("workspace", "acme")
	rec = serveOAuth(e.h, oauthReq("GET", oauthAuthorizePath+"?"+q.Encode(), "", e.hubot, nil))
	if body := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(body, `name="workspace" value="acme"`) || strings.Contains(body, e.r1) {
		t.Fatalf("acme's consent page = %d %s", rec.Code, body)
	}
	q.Set("workspace", "nope")
	if rec := serveOAuth(e.h, oauthReq("GET", oauthAuthorizePath+"?"+q.Encode(), "", e.hubot, nil)); rec.Code != http.StatusForbidden {
		t.Fatalf("a workspace hubot is not in = %d, want 403", rec.Code)
	}

	// one repository, read only
	tok, _ := e.consent(t, e.hubot, url.Values{"workspace": {"default"}, "repos": {"some"}, "repo": {e.r1}, "access": {"read"}})
	w := e.mcp(t, tok)
	if list := call[cardListOut](t, w, "card_list", map[string]any{}); len(list.Cards) != 1 || list.Cards[0].Key != e.k1 {
		t.Fatalf("card_list = %+v, want r1's card alone", list.Cards)
	}
	toolError(t, w, "card_get", map[string]any{"key": e.k2}, "not_found")
	toolError(t, w, "card_queue", map[string]any{"agent": "a", "key": e.k1}, "forbidden")

	// the member's own workspace acme, where they own every repository
	tok, _ = e.consent(t, e.hubot, url.Values{"workspace": {"acme"}})
	w = e.mcp(t, tok)
	toolError(t, w, "card_get", map[string]any{"key": e.k1}, "not_found")
	repo := call[store.Repo](t, w, "repo_register", map[string]any{"agent": "a", "url": "https://github.com/acme/one"})
	if id, err := e.st.RepoWorkspace(context.Background(), repo.Hash); err != nil || id == store.DefaultWorkspace {
		t.Fatalf("repo_register put %s in workspace %d, %v; want acme", repo.Hash, id, err)
	}

	for _, bad := range []url.Values{
		{"workspace": {"nope"}},
		{"repos": {"some"}},
		{"repos": {"some"}, "repo": {"DEADBEEF"}},
		{"access": {"admin"}},
	} {
		if _, status := e.consent(t, e.hubot, bad); status == http.StatusOK {
			t.Errorf("consent %v was accepted", bad)
		}
	}
	if _, status := e.consent(t, e.other, url.Values{}); status != http.StatusUnauthorized {
		t.Errorf("consent by a non-member = %d, want 401", status)
	}
}

// TestMCPOtherWorkspaceNotFound: a token of workspace acme finds none of the default workspace's
// keys or hashes with any tool, and a read token may call no tool that writes.
func TestMCPOtherWorkspaceNotFound(t *testing.T) {
	e := newTokEnv(t)
	_, acme := e.mint(t, e.hubot, "/api/v1/w/acme/tokens", `{"name":"acme","access":"write","allRepos":true}`)
	_, reader := e.mint(t, e.hubot, "/api/v1/tokens", `{"name":"ro","access":"read","allRepos":true}`)
	byKey := func(extra ...any) map[string]any {
		m := map[string]any{"agent": "a", "key": e.k1, "pick_token": "x"}
		for i := 0; i+1 < len(extra); i += 2 {
			m[extra[i].(string)] = extra[i+1]
		}
		return m
	}
	calls := map[string]map[string]any{
		"repo_sync":      {"agent": "a", "repo": e.r1},
		"repo_rules":     {"repo": e.r1},
		"run_report":     {"agent": "a", "repo": e.r1, "reason": "done"},
		"card_list":      {"repos": []string{e.r1}},
		"card_get":       {"key": e.k1},
		"card_tree":      {"key": e.k1},
		"card_file":      {"agent": "a", "repo": e.r1, "type": "task", "subject": "x"},
		"card_file_tree": {"agent": "a", "repo": e.r1, "root": map[string]any{"type": "task", "subject": "x"}},
		"card_pick":      {"agent": "a", "key": e.k1},
		"card_queue":     {"agent": "a", "key": e.k1},
		"card_convert":   {"agent": "a", "key": e.k1, "type": "bug", "dry_run": true},
		"card_unqueue":   {"agent": "a", "key": e.k1},
		"card_wait":      {"repo": e.r1, "timeout_seconds": 1},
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
	other := e.mcp(t, acme)
	for name, args := range calls {
		toolError(t, other, name, args, "not_found")
	}
	toolError(t, other, "card_get", map[string]any{"key": "CO-1", "repo": e.r1}, "not_found")
	toolError(t, other, "card_wait", map[string]any{"repo": e.r1, "timeout_seconds": 1, "goals": true}, "not_found")

	read := e.mcp(t, reader)
	calls["repo_register"] = map[string]any{"agent": "a", "url": "https://github.com/o/x"}
	for name, args := range calls {
		if !readTools[name] {
			toolError(t, read, name, args, "forbidden")
		}
	}
}

// TestRulesOnlyByManagers: only an owner's or admin's token sends rules; rules an agent sends
// never make a repository public; and the rules log records the token's member.
func TestRulesOnlyByManagers(t *testing.T) {
	e := newTokEnv(t)
	ctx := context.Background()
	_, member := e.mint(t, e.hubot, "/api/v1/tokens", `{"name":"m","access":"write","allRepos":true}`)
	_, owner := e.mint(t, e.owner, "/api/v1/tokens", `{"name":"o","access":"write","allRepos":true}`)
	public := "version: 1\nseo:\n  visibility: public\nverify:\n  - make check\n"

	m := e.mcp(t, member)
	toolError(t, m, "repo_sync", map[string]any{"agent": "a", "repo": e.r1, "rules_yaml": public}, "forbidden")
	toolError(t, m, "repo_sync", map[string]any{"agent": "a", "repo": e.r1, "defaults_yaml": "verify:\n  - x\n"}, "forbidden")

	o := e.mcp(t, owner)
	synced := call[repoSyncOut](t, o, "repo_sync", map[string]any{"agent": "a", "repo": e.r1, "rules_yaml": public})
	if synced.Rules.Visibility != "private" || !slices.Equal(synced.Rules.Verify, []string{"make check"}) {
		t.Fatalf("owner's rules_yaml = %+v, want verify kept and private", synced.Rules)
	}
	synced = call[repoSyncOut](t, o, "repo_sync", map[string]any{"agent": "a", "repo": e.r1, "rules_yaml": "version: 1\n",
		"defaults_yaml": "version: 1\nseo:\n  visibility: public\n"})
	if synced.Rules.Visibility != "private" || synced.Sources["seo.visibility"] != store.FromBuiltIn {
		t.Fatalf("home defaults made it %s from %s, want private built-in", synced.Rules.Visibility, synced.Sources["seo.visibility"])
	}
	// a repository the default branch made public stays so under an agent's rules
	if _, _, err := e.st.SyncRules(ctx, e.r2, []byte(public), store.SourceRemote, store.System); err != nil {
		t.Fatal(err)
	}
	if _, r, err := e.st.SyncRules(ctx, e.r2, []byte(public), store.SourceAgent, store.Actor{Kind: "agent", Name: "a"}); err != nil || r.Visibility != "public" {
		t.Fatalf("agent rules over public = %+v, %v; want public kept", r, err)
	}

	db, err := sql.Open("sqlite", e.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var members []string
	rows, err := db.Query("SELECT actor_member FROM repo_rules_log WHERE repo = ? ORDER BY seq", e.r1)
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
		t.Fatalf("rules log members = %v, want octocat on each change", members)
	}
}
