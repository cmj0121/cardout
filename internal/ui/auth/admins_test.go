package auth_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// accounts is a GitHub that finds each login under its id.
func accounts(ids map[string]int64) uitest.GitHub {
	g := uitest.GitHub{Accounts: map[string]gitsrc.GitHubUser{}}
	for login, id := range ids {
		g.Accounts[login] = gitsrc.GitHubUser{ID: id, Login: login}
	}
	return g
}

// githubDown is a GitHub that cannot answer.
var githubDown = uitest.GitHub{Err: &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}}

// startAdmins is a server's start with logins listed over st.
func startAdmins(t *testing.T, st store.Users, api gitsrc.GitHubAPI, logins ...string) (*auth.Admins, *apptest.LogBuf) {
	t.Helper()
	logs := &apptest.LogBuf{}
	a := auth.NewAdmins(logins, st, api, zerolog.New(logs))
	if err := a.Pin(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a, logs
}

func wantPins(t *testing.T, st store.Users, want map[string]int64) {
	t.Helper()
	if got, err := st.AdminPins(context.Background()); err != nil || !maps.Equal(got, want) {
		t.Fatalf("AdminPins = %v, %v; want %v", got, err, want)
	}
}

// signedIn signs user in as login and checks whether that makes them an admin.
func signedIn(t *testing.T, a *auth.Admins, user int64, login string, want bool) {
	t.Helper()
	if got, err := a.SignedIn(context.Background(), user, login); err != nil || got != want {
		t.Fatalf("SignedIn(%d, %s) = %v, %v; want %v", user, login, got, err, want)
	}
	if got := a.Is(reqctx.Caller{ID: user, Login: login}); got != want {
		t.Fatalf("Is(%d, %s) = %v, want %v", user, login, got, want)
	}
}

// TestAdminsPinnedByID: a listed login is pinned at start to the id GitHub gives; whoever holds
// the login later is no admin, the renamed admin stays one, and unlisting the login drops its pin.
func TestAdminsPinnedByID(t *testing.T) {
	st, _ := uitest.SecretStore(t)
	a, _ := startAdmins(t, st, accounts(map[string]int64{"boss": 7, "deputy": 8}), " Boss ", "deputy", "BOSS")
	wantPins(t, st, map[string]int64{"boss": 7, "deputy": 8})
	signedIn(t, a, 7, "Boss", true)

	// the login was renamed and taken: the stored pin is kept without asking GitHub again
	a, logs := startAdmins(t, st, accounts(map[string]int64{"boss": 9}), "boss")
	wantPins(t, st, map[string]int64{"boss": 7})
	signedIn(t, a, 9, "boss", false)
	if !strings.Contains(logs.String(), `"pinned_user":7`) {
		t.Fatalf("the other holder of the login is not logged: %s", logs.String())
	}
	signedIn(t, a, 7, "renamed", true)
	signedIn(t, a, 8, "deputy", false)

	// unlisting every login leaves the owner as the admin
	a, _ = startAdmins(t, st, githubDown)
	wantPins(t, st, map[string]int64{})
	signedIn(t, a, 7, "boss", false)
	if !a.Is(reqctx.Caller{ID: 1, Owner: true}) {
		t.Fatal("the owner is not the admin with no logins listed")
	}
}

// TestAdminsNotFound: a login GitHub does not know is not pinned, at its first sign-in either,
// until a later start finds it.
func TestAdminsNotFound(t *testing.T) {
	st, _ := uitest.SecretStore(t)
	uitest.Session(t, st, "boss", "") // a stored account does not stand in for GitHub's answer
	a, logs := startAdmins(t, st, accounts(nil), "boss")
	if !strings.Contains(logs.String(), `"level":"warn"`) {
		t.Fatalf("no warning: %s", logs.String())
	}
	signedIn(t, a, uitest.GhID("boss"), "boss", false)
	wantPins(t, st, map[string]int64{})

	a, _ = startAdmins(t, st, accounts(map[string]int64{"boss": uitest.GhID("boss")}), "boss")
	signedIn(t, a, uitest.GhID("boss"), "boss", true)
}

// TestAdminsGitHubDown: when GitHub cannot answer, a login is not pinned, to the account stored
// under it or at its first sign-in, and the failure is logged; a later start pins it. An
// enterprise's managed user is pinned to the stored account's id, or else at the first sign-in.
func TestAdminsGitHubDown(t *testing.T) {
	for name, api := range map[string]gitsrc.GitHubAPI{"unreachable": githubDown, "none": nil} {
		t.Run(name, func(t *testing.T) {
			st, _ := uitest.SecretStore(t)
			uitest.Session(t, st, "Stored", "") // since renamed away; someone else may hold the login now
			uitest.Session(t, st, "stored_acme", "")
			a, logs := startAdmins(t, st, api, "stored", "fresh", "stored_acme", "fresh_acme")
			wantPins(t, st, map[string]int64{"stored_acme": uitest.GhID("stored_acme")})
			for _, login := range []string{"stored", "fresh"} {
				if !strings.Contains(logs.String(), `{"level":"error","error":`) || !strings.Contains(logs.String(), `"login":"`+login+`"`) {
					t.Fatalf("no error naming %s: %s", login, logs.String())
				}
			}
			signedIn(t, a, uitest.GhID("Stored"), "stored", false)
			signedIn(t, a, 7, "Fresh", false)
			if s := logs.String(); strings.Contains(s, "pinned_user") || strings.Count(s, "stays unpinned until a start finds it on GitHub") != 2 {
				t.Fatalf("an unpinned login's sign-in reads as a takeover: %s", s)
			}
			signedIn(t, a, 8, "fresh_acme", true)
			signedIn(t, a, 9, "fresh_acme", false)
			wantPins(t, st, map[string]int64{"stored_acme": uitest.GhID("stored_acme"), "fresh_acme": 8})

			a, _ = startAdmins(t, st, accounts(map[string]int64{"stored": 5, "fresh": 6}), "stored", "fresh", "stored_acme", "fresh_acme")
			signedIn(t, a, 5, "stored", true)
			signedIn(t, a, 6, "fresh", true)
		})
	}
}

// TestAdminsManagedUser: an enterprise's managed user is pinned to the id GitHub gives, and when
// GitHub hides them to the stored account's or else at the first sign-in; a login without an
// underscore that GitHub does not know stays unpinned.
func TestAdminsManagedUser(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users/seen_acme" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"id":6,"login":"seen_acme"}`)
	}))
	t.Cleanup(gh.Close)
	st, _ := uitest.SecretStore(t)
	uitest.Session(t, st, "stored_acme", "")
	a, logs := startAdmins(t, st, gitsrc.NewGitHubAPI(nil, gh.URL, zerolog.Nop()), "seen_acme", "stored_acme", "Jane_acme", "jane-acme")
	wantPins(t, st, map[string]int64{"seen_acme": 6, "stored_acme": uitest.GhID("stored_acme")})
	if n := strings.Count(logs.String(), "enterprise's managed user"); n != 2 {
		t.Fatalf("logged %d hidden managed users, want 2: %s", n, logs.String())
	}
	signedIn(t, a, 7, "jane_acme", true)
	signedIn(t, a, 8, "jane_acme", false)
	signedIn(t, a, 9, "jane-acme", false)
}

// TestAdminsGitHubWins: GitHub's id is pinned over the stored account's, with a warning.
func TestAdminsGitHubWins(t *testing.T) {
	st, _ := uitest.SecretStore(t)
	uitest.Session(t, st, "boss", "")
	a, logs := startAdmins(t, st, accounts(map[string]int64{"boss": 7}), "boss")
	if !strings.Contains(logs.String(), `"stored_user":`) {
		t.Fatalf("no warning of the disagreement: %s", logs.String())
	}
	signedIn(t, a, uitest.GhID("boss"), "boss", false)
	signedIn(t, a, 7, "boss", true)
}

// hangingLookup is a GitHub API whose look-up by login waits until its context ends.
type hangingLookup struct{ uitest.GitHub }

func (hangingLookup) UserByLogin(ctx context.Context, _, _ string) (gitsrc.GitHubUser, error) {
	<-ctx.Done()
	return gitsrc.GitHubUser{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
}

// TestAdminsPinIsBounded: a GitHub that never answers delays the start by one timeout, however
// many logins are listed.
func TestAdminsPinIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		startAdmins(t, apptest.FakeStore{}, hangingLookup{}, "a", "b", "c")
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("Pin took %v", d)
		}
	})
}

// failingPins is a store whose pins cannot be written.
type failingPins struct{ apptest.FakeStore }

func (failingPins) SetAdminPin(context.Context, string, int64) error { return errors.New("disk full") }

// TestAdminsStoreFails: a store failure ends the start, and a first sign-in that cannot be pinned
// is no admin.
func TestAdminsStoreFails(t *testing.T) {
	a := auth.NewAdmins([]string{"boss"}, apptest.FakeStore{Err: errors.New("gone")}, nil, zerolog.Nop())
	if err := a.Pin(context.Background()); err == nil {
		t.Fatal("Pin over a broken store = nil")
	}
	a, _ = startAdmins(t, failingPins{}, nil, "boss_acme")
	if ok, err := a.SignedIn(context.Background(), 7, "boss_acme"); ok || err == nil {
		t.Fatalf("SignedIn = %v, %v; want the store's failure", ok, err)
	}
	if a.Is(reqctx.Caller{ID: 7}) {
		t.Fatal("an unstored pin makes an admin")
	}
}

// finishSignIn runs a whole sign-in and returns the callback's answer.
func finishSignIn(t *testing.T, e *uitest.Auth) *httptest.ResponseRecorder {
	t.Helper()
	ck, loc := e.Start(t, "#/board")
	return e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck)
}

// TestServiceAdminSignsIn: in service mode a listed admin who is a member of nothing signs in and
// the session says they are an admin, yet they reach no workspace; another GitHub user holding the
// login is refused.
func TestServiceAdminSignsIn(t *testing.T) {
	boss := gitsrc.GitHubUser{ID: 7, Login: "boss"}
	api := accounts(map[string]int64{"boss": 7})
	api.Account = boss
	e := uitest.NewServiceAuth(t, api, server.WithAdmins(uitest.Admins(t, api, "boss")))
	s := e.SignIn(t)
	cookies := []*http.Cookie{s}
	if body := e.Do(t, uitest.Req{Path: "/api/v1/session", Cookies: cookies}).Body.String(); !strings.Contains(body, `"login":"boss"`) || !strings.Contains(body, `"admin":true`) {
		t.Fatalf("session = %s, want boss as an admin", body)
	}
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/admin/audit", Cookies: cookies}); rec.Code != http.StatusOK {
		t.Fatalf("admin audit = %d %s", rec.Code, rec.Body)
	}
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/workspaces", Cookies: cookies}); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("workspaces = %d %s, want none", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/v1/repos", "/api/v1/w/default/members"} {
		uitest.WantError(t, e.Do(t, uitest.Req{Path: path, Cookies: cookies}), http.StatusNotFound, "not_found")
	}
	if rec := e.Do(t, uitest.Req{Path: "/oauth/authorize?" + authorizeQuery(oauthRedirect).Encode(), Cookies: cookies}); rec.Code != http.StatusForbidden {
		t.Fatalf("an admin's OAuth authorize = %d, want 403", rec.Code)
	}

	taken := api
	taken.Account = gitsrc.GitHubUser{ID: 9, Login: "boss"}
	e = uitest.NewServiceAuth(t, taken, server.WithAdmins(uitest.Admins(t, api, "boss")))
	if rec := finishSignIn(t, e); rec.Code != http.StatusForbidden || uitest.CookieOf(rec, auth.SessionCookie) != nil {
		t.Fatalf("callback of another user with the login = %d, want 403", rec.Code)
	}
}

// TestServiceAdminPinnedAtSignIn: a sign-in itself pins an enterprise's managed user GitHub could
// not name at start, and is admitted by it.
func TestServiceAdminPinnedAtSignIn(t *testing.T) {
	api := uitest.GitHub{Account: gitsrc.GitHubUser{ID: 7, Login: "boss_acme"}}
	admins := uitest.Admins(t, githubDown, "boss_acme")
	e := uitest.NewServiceAuth(t, api, server.WithAdmins(admins))
	e.SignIn(t)
	if !admins.Is(reqctx.Caller{ID: 7}) {
		t.Fatal("the first sign-in did not pin the admin")
	}
}

// TestServiceSessionAdmin: without listed logins the owner is the admin; with them the owner is
// one only when listed.
func TestServiceSessionAdmin(t *testing.T) {
	owner := uitest.GitHub{Account: uitest.Octocat, Emails: uitest.OwnerEmails}
	for want, opts := range map[string][]server.Option{
		`"admin":true`:  nil,
		`"admin":false`: {server.WithAdmins(uitest.Admins(t, accounts(map[string]int64{"boss": 7}), "boss"))},
	} {
		e := uitest.NewServiceAuth(t, owner, opts...)
		if body := e.Do(t, uitest.Req{Path: "/api/v1/session", Cookies: []*http.Cookie{e.SignIn(t)}}).Body.String(); !strings.Contains(body, want) {
			t.Errorf("owner's session = %s, want %s", body, want)
		}
	}
}

// TestDeactivatedSignIn: in every mode a deactivated user's sign-in goes back to the sign-in page
// saying so, member of a workspace or not, and pins no admin login.
func TestDeactivatedSignIn(t *testing.T) {
	api := uitest.GitHub{Account: uitest.Octocat}
	for name, newAuth := range map[string]func(*testing.T, gitsrc.GitHubAPI, ...server.Option) *uitest.Auth{
		"local": uitest.NewAuth, "service": uitest.NewServiceAuth,
	} {
		t.Run(name, func(t *testing.T) {
			admins := uitest.Admins(t, githubDown, "octocat")
			e := newAuth(t, api, server.WithAdmins(admins))
			uitest.Session(t, e.St, "octocat", "")
			if _, err := e.St.DeactivateUser(t.Context(), uitest.Octocat.ID); err != nil {
				t.Fatal(err)
			}
			rec := finishSignIn(t, e)
			if rec.Header().Get("Location") != "/#/signin?error=deactivated" || uitest.CookieOf(rec, auth.SessionCookie) != nil {
				t.Fatalf("callback = %d %q, want the deactivated error without a session", rec.Code, rec.Header().Get("Location"))
			}
			if admins.Is(reqctx.Caller{ID: uitest.Octocat.ID}) {
				t.Fatal("a deactivated user was pinned as an admin")
			}
		})
	}
}

// deactivatingUser is a GitHub API whose email read, which comes after the callback read the
// user's state, deactivates the user signing in.
type deactivatingUser struct {
	uitest.GitHub
	st *store.Store
}

func (d deactivatingUser) UserEmails(ctx context.Context, token string) ([]gitsrc.GitHubEmail, error) {
	if _, err := (*d.st).DeactivateUser(ctx, d.Account.ID); err != nil {
		return nil, err
	}
	return d.GitHub.UserEmails(ctx, token)
}

// TestDeactivatedDuringSignIn: a deactivation that comes between the callback's check and the
// session's write is told the same way.
func TestDeactivatedDuringSignIn(t *testing.T) {
	api := deactivatingUser{uitest.GitHub{Account: uitest.Octocat, Emails: uitest.OwnerEmails}, new(store.Store)}
	e := uitest.NewServiceAuth(t, api)
	*api.st = e.St
	uitest.Session(t, e.St, "octocat", "")
	rec := finishSignIn(t, e)
	if rec.Header().Get("Location") != "/#/signin?error=deactivated" || uitest.CookieOf(rec, auth.SessionCookie) != nil {
		t.Fatalf("callback = %d %q, want the deactivated error without a session", rec.Code, rec.Header().Get("Location"))
	}
}

// TestMayDeactivate: neither an admin nor the owner may be deactivated, and no one while the
// owner has yet to sign in.
func TestMayDeactivate(t *testing.T) {
	st, _ := uitest.SecretStore(t)
	au := auth.NewSignIn(uitest.SignInConfig(uitest.SvcPublic, uitest.NoOAuth), nil, st, zerolog.Nop())
	auth.NewService(auth.ServiceConfig{Owner: uitest.SvcOwner}, au, st, nil, zerolog.Nop())
	au.AdmitAdmins(uitest.Admins(t, accounts(map[string]int64{"boss": 7}), "boss"))
	want := func(user int64, code core.Code, msg string) {
		t.Helper()
		err := au.MayDeactivate(context.Background(), user)
		if code == "" && err == nil {
			return
		}
		if core.CodeOf(err) != code || !strings.Contains(err.Error(), msg) {
			t.Fatalf("MayDeactivate(%d) = %v, want %s %q", user, err, code, msg)
		}
	}
	want(7, core.Conflict, "admin")
	want(8, core.Conflict, "the owner must sign in once first")
	uitest.Session(t, st, "octocat", "owner@example.com")
	want(uitest.Octocat.ID, core.Conflict, "owner")
	want(7, core.Conflict, "admin")
	want(8, "", "")
}

// TestSignInAlerts: in service mode a first sign-in tells the admins of a new user, and each
// sign-in of an admin says so; another user's later sign-in tells them nothing, nor does any
// sign-in outside service mode.
func TestSignInAlerts(t *testing.T) {
	owner := uitest.GitHub{Account: uitest.Octocat, Emails: uitest.OwnerEmails}
	a := uitest.NewAlerts(t)
	e := uitest.NewServiceAuth(t, owner, server.WithAlerts(a.N))
	e.SignIn(t)
	e.SignIn(t)
	if got, want := a.Sent(t), []string{`Admin signed in: "octocat"`, `Admin signed in: "octocat"`, `New user: "octocat"`}; !slices.Equal(got, want) {
		t.Fatalf("owner's alerts = %q, want %q", got, want)
	}

	// with admins listed, the owner is not one of them
	a = uitest.NewAlerts(t)
	e = uitest.NewServiceAuth(t, owner, server.WithAlerts(a.N), server.WithAdmins(uitest.Admins(t, accounts(map[string]int64{"boss": 7}), "boss")))
	uitest.Session(t, e.St, "octocat", "") // known before this version's first sign-in
	e.SignIn(t)
	if got := a.Sent(t); len(got) != 0 {
		t.Fatalf("a known user's alerts = %q", got)
	}

	a = uitest.NewAlerts(t)
	uitest.NewAuth(t, owner, server.WithAlerts(a.N)).SignIn(t)
	if got := a.Sent(t); len(got) != 0 {
		t.Fatalf("alerts outside service mode = %q", got)
	}
}

// signingInMeanwhile is a GitHub API whose email read, which comes after the callback read the
// user's state, lets another sign-in of the same user in first, as a concurrent callback would.
type signingInMeanwhile struct {
	uitest.GitHub
	st *store.Store
}

func (d signingInMeanwhile) UserEmails(ctx context.Context, token string) ([]gitsrc.GitHubEmail, error) {
	if _, err := (*d.st).SignIn(ctx, core.GitHubAccount{UserID: d.Account.ID, Login: d.Account.Login, Token: "gho_other"}, time.Hour); err != nil {
		return nil, err
	}
	return d.GitHub.UserEmails(ctx, token)
}

// TestSignInRaceOneNewUser: of two sign-ins of one new user that both read them as unknown, only
// the one that stored them first tells of a new user.
func TestSignInRaceOneNewUser(t *testing.T) {
	api := signingInMeanwhile{uitest.GitHub{Account: uitest.Octocat, Emails: uitest.OwnerEmails}, new(store.Store)}
	a := uitest.NewAlerts(t)
	e := uitest.NewServiceAuth(t, api, server.WithAlerts(a.N))
	*api.st = e.St
	e.SignIn(t)
	if got, want := a.Sent(t), []string{`Admin signed in: "octocat"`}; !slices.Equal(got, want) {
		t.Fatalf("alerts = %q, want %q", got, want)
	}
}
