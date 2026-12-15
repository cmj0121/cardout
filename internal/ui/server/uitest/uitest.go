// Package uitest is the shared harness of the ui packages' tests: the real server built on a
// temporary SQLite store with fakes of GitHub, the requests and sessions the tests send it, and
// the MCP and event-stream clients they read it with.
package uitest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/web"
)

// The local-mode server of the tests listens on Listen, whose origin is Canonical.
const (
	Listen    = "127.0.0.1:8080"
	Canonical = "http://" + Listen
	// Loopback is the peer a local-mode request comes from unless it names another.
	Loopback = "127.0.0.1:1234"
)

// The service-mode server of the tests: SvcPublic is its public URL, SvcOwner its owner's email
// and SvcToken its static bearer; SvcRemote is a client elsewhere and SvcProxy a trusted proxy.
const (
	SvcToken  = "service-token-0123456789abcdefghijklmnop"
	SvcPublic = "https://cards.example.com"
	SvcHost   = "cards.example.com"
	SvcOwner  = "Owner@Example.com"
	SvcRemote = "203.0.113.9:4321"
	SvcProxy  = "10.0.0.5:4000"
)

// StateCookie is the name of the cookie that carries a sign-in's state over plain http, and
// SecureStateCookie its name over https.
const (
	StateCookie       = "cardout_oauth_state"
	SecureStateCookie = "__Host-" + StateCookie
)

// Octocat is the GitHub account the fakes sign in.
var Octocat = gitsrc.GitHubUser{ID: 583231, Login: "octocat", Name: "The Octocat", AvatarURL: "https://avatars.example/o"}

// OwnerEmails lists SvcOwner verified, among other addresses.
var OwnerEmails = []gitsrc.GitHubEmail{{Email: "octo@users.noreply.github.com", Verified: true}, {Email: "owner@example.com", Verified: true}}

// GhID is the GitHub user id of login in tests: the fixed one of a known account, else one
// derived from the login.
func GhID(login string) int64 {
	switch login {
	case "octocat":
		return 583231
	case "ghost":
		return 10137
	case "mallory":
		return 66
	case "hubot":
		return 108
	}
	var h int64 = 7
	for _, c := range login {
		h = (h*31 + int64(c)) % 1_000_000_007
	}
	return h + 1000
}

// NewServer is server.New over st with the board's assets and a fresh apptest.Reader (later
// opts may replace it).
func NewServer(logger zerolog.Logger, st store.Store, opts ...server.Option) http.Handler {
	return server.New(logger, web.Assets(), st, append([]server.Option{server.WithReader(apptest.NewReader())}, opts...)...)
}

// Guard is h as server.Run serves it on a listener bound to listen: behind the gates, the host
// guard, the security headers and the request id. logger is the one h was built with, which a
// request's log lines go to; opts are Run's.
func Guard(t *testing.T, logger zerolog.Logger, h http.Handler, listen string, opts ...server.Option) http.Handler {
	t.Helper()
	g, err := server.Handler(h, listen, logger, opts...)
	if err != nil {
		t.Fatalf("server.Handler(%q): %v", listen, err)
	}
	return g
}

// Serve starts an httptest server of h behind Guard on the server's own address.
func Serve(t *testing.T, logger zerolog.Logger, h http.Handler, opts ...server.Option) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = Guard(t, logger, h, srv.Listener.Addr().String(), opts...)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// SecretStore opens a store on a temporary SQLite file that can keep GitHub tokens, and returns
// the file's path.
func SecretStore(t *testing.T) (store.Store, string) {
	t.Helper()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/cardout.db"
	return apptest.OpenStoreAt(t, path, sqlstore.WithSecret(box)), path
}

// Session signs login in on st, with GitHub token "gho_<login>", and returns the session's
// cookie; ownerEmail, when not empty, admits it as the server's owner.
func Session(t *testing.T, st store.Store, login, ownerEmail string) *http.Cookie {
	t.Helper()
	v, err := st.SignIn(t.Context(), core.GitHubAccount{UserID: GhID(login), Login: login, Name: login, Token: "gho_" + login, OwnerEmail: ownerEmail}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: auth.SessionCookie, Value: v}
}

// Admins pins logins through api, as serve does at start, keeping the pins in memory alone.
func Admins(t *testing.T, api gitsrc.GitHubAPI, logins ...string) *auth.Admins {
	t.Helper()
	a := auth.NewAdmins(logins, apptest.FakeStore{}, api, zerolog.Nop())
	if err := a.Pin(t.Context()); err != nil {
		t.Fatal(err)
	}
	return a
}

// SignInConfig is GitHub sign-in on origin with apptest's client, its OAuth endpoints under
// endpoint; the token endpoint takes the client's credentials as parameters, as FakeOAuth reads them.
func SignInConfig(origin, endpoint string) auth.Config {
	return auth.Config{
		ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: origin + "/auth/github/callback",
		Endpoint: oauth2.Endpoint{AuthURL: endpoint + "/authorize", TokenURL: endpoint + "/token", AuthStyle: oauth2.AuthStyleInParams},
	}
}

// NoOAuth is an OAuth endpoint nothing listens on, for a server whose tests never sign in through GitHub.
const NoOAuth = "http://127.0.0.1:1"

// WaitUntil polls cond until it holds, failing after 5 seconds of waiting for what.
func WaitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
