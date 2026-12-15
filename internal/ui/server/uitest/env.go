// The local-mode servers the tests run: a bare API, one with GitHub sign-in, one with workspaces.

package uitest

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server"
)

// API is the bare handler of server.New in local mode, without sign-in or the listener's gates.
type API struct {
	H    http.Handler
	Path string // the SQLite file of St
	Rd   *apptest.Reader
	St   store.Store
}

// NewAPI serves a fresh store, opened with opts, reading repositories through a fake Reader.
func NewAPI(t *testing.T, opts ...sqlstore.Option) *API {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cardout.db")
	rd := apptest.NewReader()
	st := apptest.OpenStoreAt(t, path, opts...)
	return &API{H: NewServer(zerolog.Nop(), st, server.WithReader(rd)), Path: path, Rd: rd, St: st}
}

// Do sends a request as an agent's script does, without an Origin.
func (e *API) Do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return Do(e.H, Req{Method: method, Path: path, Body: body})
}

// DoOrigin sends a request as the board's browser does, with an Origin header.
func (e *API) DoOrigin(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return Do(e.H, Req{Method: method, Path: path, Body: body, Origin: Canonical})
}

// OK sends a request, requires status want and decodes the body into T.
func OK[T any](t *testing.T, e *API, method, path, body string, want int) T {
	t.Helper()
	rec := e.Do(t, method, path, body)
	if rec.Code != want {
		t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body.String(), want)
	}
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s %s: %v (%s)", method, path, err, rec.Body.String())
	}
	return v
}

// Fail sends a request and requires the error code, with its status.
func (e *API) Fail(t *testing.T, method, path, body, code string) {
	t.Helper()
	AssertError(t, e.Do(t, method, path, body), code)
}

// SetStatus writes a card's status straight into the database.
func (e *API) SetStatus(t *testing.T, key, status string) {
	t.Helper()
	apptest.ExecAt(t, e.Path, "UPDATE cards SET status=? WHERE key=?", status, key)
}

// Seed registers apptest.RepoA with a story, a task beneath it and a bug on top, and
// apptest.RepoB with one task.
func (e *API) Seed(t *testing.T) {
	t.Helper()
	OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/cardout"}`, 201)
	OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/wisdom"}`, 201)
	OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"story","subject":"Epic"}`, 201)
	OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards",
		`{"type":"task","subject":"Task","summary":"s","ac":["a"],"parent":"`+apptest.KeyA(1)+`"}`, 201)
	OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"bug","subject":"Bug","place":"top"}`, 201)
	OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoB+"/cards", `{"type":"task","subject":"Other"}`, 201)
}

// Auth is a server with GitHub sign-in against a FakeOAuth, behind the listener's handlers.
type Auth struct {
	H      http.Handler
	DBPath string // the SQLite file of St
	OAuth  *FakeOAuth
	St     store.Store
	Logs   *apptest.LogBuf
	// Base is the canonical origin; Host, Remote and Header are every request's defaults.
	Base, Host, Remote string
	Header             map[string]string
}

// NewAuth serves sign-in in local mode on Canonical, reading accounts through api.
func NewAuth(t *testing.T, api gitsrc.GitHubAPI, opts ...server.Option) *Auth {
	t.Helper()
	st, path := SecretStore(t)
	f := NewFakeOAuth(t, Canonical)
	logs := &apptest.LogBuf{}
	logger := zerolog.New(logs).Level(zerolog.DebugLevel)
	h := NewServer(logger, st, append([]server.Option{server.WithGitHubAPI(api), server.WithAuth(SignInConfig(Canonical, f.URL))}, opts...)...)
	return &Auth{H: Guard(t, logger, h, Listen), DBPath: path, OAuth: f, St: st, Logs: logs, Base: Canonical, Host: Listen, Remote: Loopback}
}

// NewServiceAuth serves sign-in in service mode for owner SvcOwner on SvcPublic behind a
// trusted proxy (10.0.0.0/8) that reports https; requests come from that proxy by default. opts
// follow the mode's.
func NewServiceAuth(t *testing.T, api gitsrc.GitHubAPI, opts ...server.Option) *Auth {
	t.Helper()
	st, path := SecretStore(t)
	f := NewFakeOAuth(t, SvcPublic)
	logs := &apptest.LogBuf{}
	mode := []server.Option{
		server.WithPublicURL(SvcPublic),
		server.WithService(auth.ServiceConfig{Token: SvcToken, Owner: SvcOwner, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}),
	}
	logger := zerolog.New(logs).Level(zerolog.DebugLevel)
	all := append([]server.Option{server.WithGitHubAPI(api), server.WithAuth(SignInConfig(SvcPublic, f.URL))}, mode...)
	h := NewServer(logger, st, append(all, opts...)...)
	return &Auth{H: Guard(t, logger, h, "0.0.0.0:8080", mode...), DBPath: path, OAuth: f, St: st, Logs: logs, Base: SvcPublic, Host: SvcHost, Remote: SvcProxy,
		Header: map[string]string{"X-Forwarded-Proto": "https"}}
}

// Do sends r with the environment's Host, Remote and Header where r names none; an environment
// that names none either is a local one, reached on Listen from Loopback.
func (e *Auth) Do(t *testing.T, r Req) *httptest.ResponseRecorder {
	t.Helper()
	if r.Host == "" {
		r.Host = cmp.Or(e.Host, Listen)
	}
	if r.Remote == "" {
		r.Remote = cmp.Or(e.Remote, Loopback)
	}
	header := map[string]string{}
	for k, v := range e.Header {
		header[k] = v
	}
	for k, v := range r.Header {
		header[k] = v
	}
	r.Header = header
	return Do(e.H, r)
}

// Start runs /auth/github/login and returns the state cookie and the authorize URL.
func (e *Auth) Start(t *testing.T, next string) (*http.Cookie, *url.URL) {
	t.Helper()
	rec := e.Do(t, Req{Path: "/auth/github/login?next=" + url.QueryEscape(next)})
	if rec.Code != http.StatusFound {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), e.OAuth.URL+"/authorize?") {
		t.Fatalf("login Location = %q", rec.Header().Get("Location"))
	}
	q := loc.Query()
	if q.Get("client_id") != apptest.ClientID || q.Get("redirect_uri") != e.Base+"/auth/github/callback" ||
		q.Get("scope") != "repo read:user user:email" || q.Get("code_challenge_method") != "S256" || len(q.Get("state")) != 64 {
		t.Fatalf("authorize query = %v", q)
	}
	if strings.Contains(loc.String(), apptest.ClientSecret) {
		t.Fatal("authorize URL carries the client secret")
	}
	// over https the state cookie is __Host- prefixed, Secure and for path /
	ck, path := CookieOf(rec, StateCookie), "/auth/github"
	if strings.HasPrefix(e.Base, "https:") {
		ck, path = CookieOf(rec, SecureStateCookie), "/"
	}
	if ck == nil || ck.Value != q.Get("state") || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Path != path || ck.MaxAge != 600 {
		t.Fatalf("state cookie = %+v", ck)
	}
	e.OAuth.Allow(q.Get("code_challenge"))
	return ck, loc
}

// Callback sends GitHub's redirect back to the server with query.
func (e *Auth) Callback(t *testing.T, query string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return e.Do(t, Req{Path: "/auth/github/callback?" + query, Cookies: cookies})
}

// SignIn completes a sign-in and returns the session cookie.
func (e *Auth) SignIn(t *testing.T) *http.Cookie {
	t.Helper()
	ck, loc := e.Start(t, "#/board")
	rec := e.Callback(t, "code="+TestCode+"&state="+loc.Query().Get("state"), ck)
	s := SessionOf(rec)
	if rec.Code != http.StatusFound || s == nil {
		t.Fatalf("callback = %d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	return s
}

// WS is the bare handler of server.New in local mode with GitHub sign-in, Owner (octocat) and
// Other (hubot) signed in.
type WS struct {
	H     http.Handler
	St    store.Store
	Path  string // the SQLite file of St
	Rd    *apptest.Reader
	Owner *http.Cookie // octocat
	Other *http.Cookie // hubot
}

// NewWS serves a fresh store without the board's assets; opts follow the reader, the GitHub API
// (Octocat's) and sign-in.
func NewWS(t *testing.T, opts ...server.Option) *WS {
	t.Helper()
	st, path := SecretStore(t)
	rd := apptest.NewReader()
	h := server.New(zerolog.Nop(), nil, st, append([]server.Option{
		server.WithReader(rd),
		server.WithGitHubAPI(GitHub{Account: Octocat}),
		server.WithAuth(SignInConfig(Canonical, NoOAuth)),
	}, opts...)...)
	return &WS{H: h, St: st, Path: path, Rd: rd, Owner: Session(t, st, "octocat", ""), Other: Session(t, st, "hubot", "")}
}

// As sends a request from a browser signed in with cookie; nil sends one without Origin or cookie.
func (e *WS) As(t *testing.T, cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := Req{Method: method, Path: path, Body: body}
	if cookie != nil {
		r.Origin, r.Cookies = Canonical, []*http.Cookie{cookie}
	}
	return Do(e.H, r)
}

// SignIn signs login in and returns the session's cookie.
func (e *WS) SignIn(t *testing.T, login string) *http.Cookie {
	t.Helper()
	return Session(t, e.St, login, "")
}

// AddWorkspace adds workspace slug with each login in its role, as PostgreSQL's CreateWorkspace
// would: SQLite creates no workspace of its own.
func (e *WS) AddWorkspace(t *testing.T, slug string, members map[string]string) {
	t.Helper()
	AddWorkspace(t, e.Path, slug, members)
}

// AddWorkspace adds workspace slug to the SQLite database at path, with each login in its role.
func AddWorkspace(t *testing.T, path, slug string, members map[string]string) {
	t.Helper()
	apptest.ExecAt(t, path, "INSERT INTO workspaces (slug, name, plan, created_at) VALUES (?, ?, 'unlimited', '2026-12-01T00:00:00.000Z')", slug, strings.ToUpper(slug))
	for login, role := range members {
		apptest.ExecAt(t, path, "INSERT INTO members (workspace_id, user_id, login, role) SELECT id, ?, ?, ? FROM workspaces WHERE slug = ?", GhID(login), login, role, slug)
	}
}
