package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// tokEnv is a service-mode server whose default workspace has repos r1 and r2 with a card
// each: octocat owns it (the server's owner) and hubot is a member granted write on r1 and read
// on r2. hubot is also a member of workspace acme.
type tokEnv struct {
	*svcEnv
	h      http.Handler
	path   string
	r1, r2 string
	k1, k2 string
	hubot  *http.Cookie
}

func newTokEnv(t *testing.T) *tokEnv {
	t.Helper()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/cardout.db"
	st := apptest.OpenStoreAt(t, path, sqlstore.WithSecret(box))
	ctx := context.Background()
	session := func(login, ownerEmail string) *http.Cookie {
		v, err := st.SignIn(ctx, core.GitHubAccount{UserID: ghID(login), Login: login, Name: login, Token: "gho_" + login, OwnerEmail: ownerEmail}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: sessionCookie, Value: v}
	}
	var repos []core.Repo
	for _, u := range []string{"https://example.invalid/o/one", "https://example.invalid/o/two"} {
		r, err := st.CreateRepo(ctx, core.NewRepo{URL: u})
		if err != nil {
			t.Fatal(err)
		}
		repos = append(repos, r)
	}
	var keys []string
	for _, r := range repos {
		c, err := st.CreateCard(ctx, core.NewCard{Repo: r.Hash, Type: "task", Subject: "work " + r.Hash}, core.Actor{Kind: "human", Name: "octocat"})
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, c.Key)
	}
	if err := st.EnsureOwner(ctx, core.DefaultWorkspace, ghID("octocat"), "octocat"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddMember(ctx, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: ghID("hubot"), Login: "hubot", Role: core.RoleMember}); err != nil {
		t.Fatal(err)
	}
	for r, access := range map[string]string{repos[0].Hash: core.AccessWrite, repos[1].Hash: core.AccessRead} {
		g := core.Grant{SubjectKind: core.GrantMember, Subject: strconv.FormatInt(ghID("hubot"), 10), Repo: r, Access: access}
		if _, err := st.SetGrant(ctx, core.DefaultWorkspace, g); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO workspaces (slug, name, plan, created_at) VALUES ('acme', 'ACME', 'unlimited', '2026-12-01T00:00:00.000Z')",
		"INSERT INTO members (workspace_id, user_id, login, role) SELECT id, " + strconv.FormatInt(ghID("hubot"), 10) + ", 'hubot', 'owner' FROM workspaces WHERE slug = 'acme'",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	logs := &apptest.LogBuf{}
	h := newTestServer(zerolog.New(logs).Level(zerolog.DebugLevel), st,
		WithGitHubAPI(fakeGitHubAPI{user: octocat}),
		WithAuth(AuthConfig{
			ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: svcPublic + "/auth/github/callback",
			Endpoint: oauth2.Endpoint{AuthURL: "http://127.0.0.1:1/authorize", TokenURL: "http://127.0.0.1:1/token"},
		}),
		WithPublicURL(svcPublic),
		WithService(ServiceConfig{Token: svcToken, Owner: svcOwner}),
	)
	e := &svcEnv{h: h, st: st, logs: logs, repo: repos[0].Hash, owner: session("octocat", "owner@example.com"), listen: "0.0.0.0:8080"}
	return &tokEnv{
		svcEnv: e, h: e.wrapped(t, e.listen), path: path,
		r1: repos[0].Hash, r2: repos[1].Hash, k1: keys[0], k2: keys[1], hubot: session("hubot", ""),
	}
}

// board sends a browser request with cookie; bearer sends an agent's with the token value.
func (e *tokEnv) board(t *testing.T, cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(t, e.h, svcClient{remote: svcRemote, host: svcHost, header: map[string]string{"Origin": svcPublic}, cookie: cookie}, method, path, body)
}

func (e *tokEnv) bearer(t *testing.T, token, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(t, e.h, svcClient{remote: svcRemote, host: svcHost, header: map[string]string{"Authorization": "Bearer " + token}}, method, path, body)
}

// mint creates an agent token for the person signed in with cookie and returns its value.
func (e *tokEnv) mint(t *testing.T, cookie *http.Cookie, path, body string) (core.AgentToken, string) {
	t.Helper()
	rec := e.board(t, cookie, "POST", path, body)
	var out createdToken
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Token == "" {
		t.Fatalf("create token = %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("a new token's answer may be cached")
	}
	return out.AgentToken, out.Token
}

func TestAgentTokensAPI(t *testing.T) {
	e := newTokEnv(t)
	tok, value := e.mint(t, e.hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true,"expiresInDays":7}`)
	if tok.Login != "hubot" || !tok.AllRepos || tok.Access != core.AccessWrite || !strings.HasPrefix(value, core.AgentTokenPrefix) {
		t.Fatalf("created %+v %q", tok, value)
	}
	rec := e.board(t, e.hubot, "GET", "/api/v1/tokens", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), value) || !strings.Contains(rec.Body.String(), `"name":"ci"`) {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	// another member sees and revokes only their own
	if rec := e.board(t, e.owner, "GET", "/api/v1/tokens", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("owner's list = %d %s", rec.Code, rec.Body)
	}
	id := strconv.FormatInt(tok.ID, 10)
	wantError(t, e.board(t, e.owner, "DELETE", "/api/v1/tokens/"+id, ""), http.StatusNotFound, "not_found")
	wantError(t, e.board(t, e.hubot, "DELETE", "/api/v1/tokens/x", ""), http.StatusBadRequest, "invalid")
	for _, body := range []string{
		`{"name":"","access":"write","allRepos":true}`,
		`{"name":"a","access":"admin","allRepos":true}`,
		`{"name":"a","access":"read","allRepos":true,"expiresInDays":366}`,
		`{"name":"a","access":"read"}`,
		`{"name":"a","access":"read","allRepos":true,"scope":"x"}`,
	} {
		wantError(t, e.board(t, e.hubot, "POST", "/api/v1/tokens", body), http.StatusBadRequest, "invalid")
	}
	// hubot may not hand a token a repository he cannot reach
	e.board(t, e.owner, "DELETE", "/api/v1/grants?subject="+strconv.FormatInt(ghID("hubot"), 10)+"&repo="+e.r2, "")
	wantError(t, e.board(t, e.hubot, "POST", "/api/v1/tokens", `{"name":"a","access":"read","repos":["`+e.r2+`"]}`), http.StatusNotFound, "not_found")

	// only a person on the board manages tokens: not the static bearer, not an agent token
	wantError(t, e.bearer(t, svcToken, "GET", "/api/v1/tokens", ""), http.StatusConflict, "forbidden")
	wantError(t, e.bearer(t, value, "POST", "/api/v1/tokens", `{"name":"b","access":"read","allRepos":true}`), http.StatusConflict, "forbidden")
	wantError(t, e.bearer(t, value, "DELETE", "/api/v1/tokens/"+id, ""), http.StatusConflict, "forbidden")

	if rec := e.bearer(t, value, "GET", "/api/v1/repos", ""); rec.Code != http.StatusOK {
		t.Fatalf("token before revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := e.board(t, e.hubot, "DELETE", "/api/v1/tokens/"+id, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := e.bearer(t, value, "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token = %d %s, want 401", rec.Code, rec.Body)
	}
}

// TestAgentTokenIsNotASession: an agent token is no session cookie, and a session's value is
// no bearer credential; both answer 401. An agent token reaches MCP and the skill, not metrics.
func TestAgentTokenIsNotASession(t *testing.T) {
	e := newTokEnv(t)
	_, value := e.mint(t, e.hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	asCookie := &http.Cookie{Name: sessionCookie, Value: value}
	if rec := e.board(t, asCookie, "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("agent token as a cookie = %d %s, want 401", rec.Code, rec.Body)
	}
	if rec := e.board(t, asCookie, "GET", "/api/v1/session", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"user":null`) {
		t.Fatalf("agent token as a cookie signs in: %d %s", rec.Code, rec.Body)
	}
	for _, s := range []*http.Cookie{e.hubot, e.owner} {
		if rec := e.bearer(t, s.Value, "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("session as a bearer = %d %s, want 401", rec.Code, rec.Body)
		}
	}
	if rec := e.bearer(t, value, "GET", "/metrics", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("agent token on metrics = %d, want 403", rec.Code)
	}
	if rec := e.bearer(t, value, "GET", "/skill/", ""); rec.Code != http.StatusOK {
		t.Fatalf("agent token on the skill = %d, want 200", rec.Code)
	}
	if rec := e.bearer(t, core.AgentTokenPrefix+"forged", "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("forged token = %d, want 401", rec.Code)
	}
}

// TestAgentTokenScope: a token reaches its own workspace alone, the repositories both it and
// its member reach, with the lesser access of the two, read again on every request.
func TestAgentTokenScope(t *testing.T) {
	e := newTokEnv(t)
	_, all := e.mint(t, e.hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	_, reader := e.mint(t, e.hubot, "/api/v1/tokens", `{"name":"ro","access":"read","allRepos":true}`)
	_, only2 := e.mint(t, e.hubot, "/api/v1/tokens", `{"name":"two","access":"write","repos":["`+e.r2+`"]}`)
	card := `{"type":"task","subject":"by token"}`

	// what each sees
	for token, want := range map[string]int{all: 2, reader: 2, only2: 1} {
		rec := e.bearer(t, token, "GET", "/api/v1/repos", "")
		var repos []core.Repo
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &repos) != nil || len(repos) != want {
			t.Fatalf("repos = %d %s, want %d", rec.Code, rec.Body, want)
		}
	}
	wantError(t, e.bearer(t, only2, "GET", "/api/v1/cards/"+e.k1, ""), http.StatusNotFound, "not_found")
	wantError(t, e.bearer(t, only2, "GET", "/api/v1/repos/"+e.r1+"/cards", ""), http.StatusNotFound, "not_found")
	// another workspace of the member answers as missing, and is not listed
	if rec := e.bearer(t, all, "GET", "/api/v1/workspaces", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "acme") {
		t.Fatalf("token's workspaces = %d %s, want default alone", rec.Code, rec.Body)
	}
	if got := oauthTokenName("cardout-0a1b"); got != "OAuth cardout-0a1b" {
		t.Fatalf("oauthTokenName = %q", got)
	}
	if got := oauthTokenName("bad id\x00"); got != "OAuth client" {
		t.Fatalf("oauthTokenName(unprintable) = %q", got)
	}
	wantError(t, e.bearer(t, all, "GET", "/api/v1/w/acme/repos", ""), http.StatusNotFound, "not_found")
	wantError(t, e.bearer(t, all, "GET", "/api/v1/w/nope/repos", ""), http.StatusNotFound, "not_found")

	// writes: a read token never; a write token where its member may write
	wantError(t, e.bearer(t, reader, "POST", "/api/v1/repos/"+e.r1+"/cards", card), http.StatusConflict, "forbidden")
	wantError(t, e.bearer(t, all, "POST", "/api/v1/repos/"+e.r2+"/cards", card), http.StatusConflict, "forbidden")
	wantError(t, e.bearer(t, only2, "POST", "/api/v1/repos/"+e.r2+"/cards", card), http.StatusConflict, "forbidden")
	rec := e.bearer(t, all, "POST", "/api/v1/repos/"+e.r1+"/cards", card)
	c := created[core.Card](t, rec)
	if got := c.Activity[0].Actor; got.Name != "ci" || got.Member != "hubot" {
		t.Fatalf("the token's event actor = %+v, want hubot / ci", got)
	}
	wantError(t, e.bearer(t, all, "PATCH", "/api/v1/repos/"+e.r1, `{"name":"x"}`), http.StatusConflict, "forbidden")
	wantError(t, e.bearer(t, all, "GET", "/api/v1/members", ""), http.StatusConflict, "forbidden")
	wantError(t, e.bearer(t, all, "POST", "/api/v1/workspaces", `{"slug":"mine"}`), http.StatusConflict, "forbidden")
	wantError(t, e.bearer(t, all, "POST", "/api/v1/repos", `{"url":"https://example.invalid/o/three"}`), http.StatusConflict, "forbidden")

	// a grant taken back is gone from the token's next request
	e.board(t, e.owner, "DELETE", "/api/v1/grants?subject="+strconv.FormatInt(ghID("hubot"), 10)+"&repo="+e.r1, "")
	wantError(t, e.bearer(t, all, "GET", "/api/v1/repos/"+e.r1+"/cards", ""), http.StatusNotFound, "not_found")
	wantError(t, e.bearer(t, all, "POST", "/api/v1/repos/"+e.r1+"/cards", card), http.StatusNotFound, "not_found")

	// a member removed takes their tokens along
	if rec := e.board(t, e.owner, "DELETE", "/api/v1/members/"+strconv.FormatInt(ghID("hubot"), 10), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	for _, token := range []string{all, reader, only2} {
		if rec := e.bearer(t, token, "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("a removed member's token = %d, want 401", rec.Code)
		}
	}
}

// TestOwnerAgentTokenManages: an owner's token reaches what the owner does, a one-repo token
// only that repository and never its setup; the static CARDOUT_TOKEN still reaches every
// repository.
func TestOwnerAgentTokenManages(t *testing.T) {
	e := newTokEnv(t)
	_, owner := e.mint(t, e.owner, "/api/v1/tokens", `{"name":"admin","access":"write","allRepos":true}`)
	// renaming stays a board action, whatever the token
	rec := e.bearer(t, owner, "PATCH", "/api/v1/repos/"+e.r1, `{"name":"renamed"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "person on the board") {
		t.Fatalf("owner token rename = %d %s", rec.Code, rec.Body)
	}
	if rec := e.bearer(t, owner, "POST", "/api/v1/repos/"+e.r2+"/cards", `{"type":"task","subject":"x"}`); rec.Code != http.StatusCreated {
		t.Fatalf("owner token writes = %d %s", rec.Code, rec.Body)
	}
	_, part := e.mint(t, e.owner, "/api/v1/tokens", `{"name":"part","access":"write","repos":["`+e.r1+`"]}`)
	rec = e.bearer(t, part, "PATCH", "/api/v1/repos/"+e.r1, `{"name":"again"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "only an owner or admin") {
		t.Fatalf("one-repo token rename = %d %s", rec.Code, rec.Body)
	}
	if rec := e.bearer(t, part, "POST", "/api/v1/repos/"+e.r1+"/cards", `{"type":"task","subject":"x"}`); rec.Code != http.StatusCreated {
		t.Fatalf("owner's one-repo token writes = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.bearer(t, part, "POST", "/api/v1/repos/"+e.r2+"/cards", `{"type":"task","subject":"x"}`), http.StatusNotFound, "not_found")

	rec = e.bearer(t, svcToken, "GET", "/api/v1/repos", "")
	var repos []core.Repo
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &repos) != nil || len(repos) != 2 {
		t.Fatalf("CARDOUT_TOKEN repos = %d %s", rec.Code, rec.Body)
	}
	if rec := e.bearer(t, svcToken, "POST", "/api/v1/repos/"+e.r2+"/cards", `{"type":"task","subject":"x"}`); rec.Code != http.StatusCreated {
		t.Fatalf("CARDOUT_TOKEN writes = %d %s", rec.Code, rec.Body)
	}
}

// tokenTransport adds an Authorization header with token to every request.
type tokenTransport struct{ token string }

func (b tokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func (e *tokEnv) mcp(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	guard, err := hostGuard(serviceGate(e.svcEnv.h), srv.Listener.Addr().String(), svcPublic, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = securityHeaders(guard)
	srv.Start()
	t.Cleanup(srv.Close)
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	sess, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: tokenTransport{token}},
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

func toolError(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any, want string) {
	t.Helper()
	res := callTool(t, sess, name, args)
	if !res.IsError || !strings.HasPrefix(resultText(res), want) {
		t.Fatalf("%s = %s, want %s", name, resultText(res), want)
	}
}

// TestAgentTokenOverMCP: MCP tool calls are held to the token as the API is, and record the member.
func TestAgentTokenOverMCP(t *testing.T) {
	e := newTokEnv(t)
	_, all := e.mint(t, e.hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	_, reader := e.mint(t, e.hubot, "/api/v1/tokens", `{"name":"ro","access":"read","repos":["`+e.r1+`"]}`)

	w := e.mcp(t, all)
	list := call[cardListOut](t, w, "card_list", map[string]any{})
	if len(list.Cards) != 2 {
		t.Fatalf("card_list = %+v, want both repos' cards", list.Cards)
	}
	filed := call[core.Card](t, w, "card_file", map[string]any{"agent": "claude-1", "repo": e.r1, "type": "task", "subject": "via mcp"})
	got := call[core.Card](t, w, "card_get", map[string]any{"key": filed.Key})
	if a := got.Activity[0].Actor; a.Kind != "agent" || a.Name != "claude-1" || a.Member != "hubot" {
		t.Fatalf("card_file actor = %+v, want hubot / claude-1", a)
	}
	toolError(t, w, "card_file", map[string]any{"agent": "claude-1", "repo": e.r2, "type": "task", "subject": "x"}, "forbidden")
	toolError(t, w, "card_queue", map[string]any{"agent": "claude-1", "key": e.k2}, "forbidden")
	toolError(t, w, "repo_register", map[string]any{"agent": "claude-1", "url": "https://example.invalid/o/x"}, "forbidden")
	toolError(t, w, "card_file", map[string]any{"agent": "claude-1", "repo": "DEADBEEF", "type": "task", "subject": "x"}, "not_found")

	r := e.mcp(t, reader)
	if list := call[cardListOut](t, r, "card_list", map[string]any{}); len(list.Cards) != 2 || list.Cards[0].Repo != e.r1 {
		t.Fatalf("read token card_list = %+v, want r1's cards only", list.Cards)
	}
	toolError(t, r, "card_get", map[string]any{"key": e.k2}, "not_found")
	toolError(t, r, "card_queue", map[string]any{"agent": "claude-1", "key": e.k1}, "forbidden")

	// CARDOUT_TOKEN keeps the default workspace's every repository over MCP
	s := e.mcp(t, svcToken)
	if list := call[cardListOut](t, s, "card_list", map[string]any{}); len(list.Cards) != 3 {
		t.Fatalf("CARDOUT_TOKEN card_list = %d cards, want 3", len(list.Cards))
	}
}
