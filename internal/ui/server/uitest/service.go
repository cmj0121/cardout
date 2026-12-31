// The service-mode servers the tests run: the owner's, and one with members, grants and agent tokens.

package uitest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server"
)

// Svc is a server in service mode with owner SvcOwner, signed in as octocat.
type Svc struct {
	H      http.Handler // server.New's handler, without the listener's handlers
	St     store.Store
	Path   string // the SQLite file of St
	Logs   *apptest.LogBuf
	Repo   string       // a repository of the default workspace
	Owner  *http.Cookie // octocat, the owner
	Other  *http.Cookie // mallory, a member of nothing
	Listen string
	logger zerolog.Logger // H's, writing to Logs
}

// svcMode is the tests' service mode: SvcPublic with the static bearer SvcToken and owner SvcOwner.
func svcMode() []server.Option {
	return []server.Option{server.WithPublicURL(SvcPublic), server.WithService(auth.ServiceConfig{Token: SvcToken, Owner: SvcOwner})}
}

// newSvc serves st in service mode, with GitHub sign-in that reaches no GitHub; opts follow the mode's.
func newSvc(t *testing.T, st store.Store, path string, opts ...server.Option) *Svc {
	t.Helper()
	logs := &apptest.LogBuf{}
	logger := zerolog.New(logs).Level(zerolog.DebugLevel)
	h := NewServer(logger, st, append([]server.Option{
		server.WithGitHubAPI(GitHub{Account: Octocat}),
		server.WithAuth(SignInConfig(SvcPublic, NoOAuth)),
	}, append(svcMode(), opts...)...)...)
	return &Svc{H: h, St: st, Path: path, Logs: logs, Listen: "0.0.0.0:8080", logger: logger}
}

// NewSvc serves a fresh store holding one repository; octocat is signed in as the owner and
// mallory as an account that is a member of nothing.
func NewSvc(t *testing.T) *Svc {
	t.Helper()
	st, path := SecretStore(t)
	repo, err := st.CreateRepo(t.Context(), core.NewRepo{URL: "https://example.invalid/cmj/cardout"})
	if err != nil {
		t.Fatal(err)
	}
	e := newSvc(t, st, path)
	e.Repo, e.Owner, e.Other = repo.Hash, Session(t, st, "octocat", "owner@example.com"), Session(t, st, "mallory", "")
	return e
}

// Wrapped is the handler behind the listener's handlers, as server.Run serves it on listen.
func (e *Svc) Wrapped(t *testing.T, listen string) http.Handler {
	t.Helper()
	return Guard(t, e.logger, e.H, listen, svcMode()...)
}

// SvcClient is where a service-mode request comes from and what it carries.
type SvcClient struct {
	Name   string
	Remote string
	Host   string
	Header map[string]string
	Cookie *http.Cookie
	Authed bool // carries a credential the server accepts
	Bad    bool // carries a credential it refuses
}

// Browser is a browser on another machine, on the public origin, signed in with cookie.
func Browser(cookie *http.Cookie) SvcClient {
	return SvcClient{Remote: SvcRemote, Host: SvcHost, Header: map[string]string{"Origin": SvcPublic}, Cookie: cookie}
}

// Bearer is an agent on another machine presenting token.
func Bearer(token string) SvcClient {
	return SvcClient{Remote: SvcRemote, Host: SvcHost, Header: map[string]string{"Authorization": "Bearer " + token}}
}

// Do sends cl's request to h, accepting JSON or an event stream as an MCP client does. The public
// URL is https, so a session cookie goes by its __Host- name (see SecureCookie).
func (e *Svc) Do(t *testing.T, h http.Handler, cl SvcClient, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	header := map[string]string{"Accept": "application/json, text/event-stream"}
	for k, v := range cl.Header {
		header[k] = v
	}
	r := Req{Method: method, Path: path, Body: body, Remote: cl.Remote, Host: cl.Host, Header: header}
	if cl.Cookie != nil {
		r.Cookies = []*http.Cookie{SecureCookie(cl.Cookie)}
	}
	return Do(h, r)
}

// SecureCookie is ck as a browser on an https public URL holds it: a session cookie under its
// __Host- name, any other cookie as it is.
func SecureCookie(ck *http.Cookie) *http.Cookie {
	if ck.Name != auth.SessionCookie {
		return ck
	}
	c := *ck
	c.Name = auth.SecureSessionCookie
	return &c
}

// Tok is a service-mode server whose default workspace holds two repos, R1 and R2, with a card
// each, K1 and K2: octocat owns it (the server's owner) and hubot is a member granted write on
// R1 and read on R2. hubot also owns workspace acme.
type Tok struct {
	*Svc
	H      http.Handler // behind the listener's handlers
	R1, R2 string
	K1, K2 string
	Hubot  *http.Cookie
}

// NewTok builds the environment Tok describes; opts follow the service mode's.
func NewTok(t *testing.T, opts ...server.Option) *Tok {
	t.Helper()
	st, path := SecretStore(t)
	ctx := t.Context()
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
	if err := st.EnsureOwner(ctx, core.DefaultWorkspace, GhID("octocat"), "octocat"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddMember(ctx, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: GhID("hubot"), Login: "hubot", Role: core.RoleMember}); err != nil {
		t.Fatal(err)
	}
	for r, access := range map[string]string{repos[0].Hash: core.AccessWrite, repos[1].Hash: core.AccessRead} {
		g := core.Grant{SubjectKind: core.GrantMember, Subject: strconv.FormatInt(GhID("hubot"), 10), Repo: r, Access: access}
		if _, err := st.SetGrant(ctx, core.DefaultWorkspace, g); err != nil {
			t.Fatal(err)
		}
	}
	AddWorkspace(t, path, "acme", map[string]string{"hubot": "owner"})
	e := newSvc(t, st, path, opts...)
	e.Repo, e.Owner = repos[0].Hash, Session(t, st, "octocat", "owner@example.com")
	return &Tok{
		Svc: e, H: e.Wrapped(t, e.Listen),
		R1: repos[0].Hash, R2: repos[1].Hash, K1: keys[0], K2: keys[1], Hubot: Session(t, st, "hubot", ""),
	}
}

// Board sends a browser request signed in with cookie.
func (e *Tok) Board(t *testing.T, cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.Do(t, e.H, Browser(cookie), method, path, body)
}

// Bearer sends an agent's request with the token value.
func (e *Tok) Bearer(t *testing.T, token, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.Do(t, e.H, Bearer(token), method, path, body)
}

// Mint creates an agent token for the person signed in with cookie and returns it and its value.
func (e *Tok) Mint(t *testing.T, cookie *http.Cookie, path, body string) (core.AgentToken, string) {
	t.Helper()
	rec := e.Board(t, cookie, "POST", path, body)
	var out struct {
		core.AgentToken
		Token string `json:"token"`
	}
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Token == "" {
		t.Fatalf("create token = %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("a new token's answer may be cached")
	}
	return out.AgentToken, out.Token
}

// MCP opens an MCP session on the server that presents the agent token on every request.
func (e *Tok) MCP(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	return e.MCPOpts(t, token, nil)
}

// MCPOpts is MCP by a client with opts.
func (e *Tok) MCPOpts(t *testing.T, token string, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	srv := Serve(t, e.logger, e.Svc.H, svcMode()...)
	return MCPSessionOpts(t, srv.URL, &http.Client{Transport: bearer{token}}, opts)
}

// bearer adds an Authorization header with the token to every request.
type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}
