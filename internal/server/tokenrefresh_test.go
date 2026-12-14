package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// fakeRefresh is GitHub's token endpoint for grant_type=refresh_token: the live refresh token
// ghr_<n> buys ghu_<n+1> and ghr_<n+1>, and is spent; any other answers bad_refresh_token, as
// GitHub does, with 200.
type fakeRefresh struct {
	*httptest.Server
	mu    sync.Mutex
	n     int
	calls int
	delay time.Duration
}

func newFakeRefresh(t *testing.T) *fakeRefresh {
	f := &fakeRefresh{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.calls++
		delay := f.delay
		f.mu.Unlock()
		time.Sleep(delay)
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/token" || r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("client_id") != testClientID ||
			r.Form.Get("client_secret") != testClientSecret || r.Form.Get("refresh_token") != fmt.Sprintf("ghr_%d", f.n) {
			fmt.Fprint(w, `{"error":"bad_refresh_token","error_description":"The refresh token passed is incorrect or expired."}`)
			return
		}
		f.n++
		fmt.Fprintf(w, `{"access_token":"ghu_%d","expires_in":28800,"refresh_token":"ghr_%d","refresh_token_expires_in":15897600,"token_type":"bearer","scope":""}`, f.n, f.n)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeRefresh) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// refreshEnv is a store with octocat signed in and the accountTokens renewing its token through
// a fakeRefresh, on a clock the test sets.
type refreshEnv struct {
	st     store.Store
	gh     *fakeRefresh
	tokens *accountTokens
	logs   *logBuf
	now    time.Time
}

func newRefreshEnv(t *testing.T, a core.GitHubAccount) *refreshEnv {
	t.Helper()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := openStoreAt(t, t.TempDir()+"/cardout.db", sqlstore.WithSecret(box))
	a.UserID, a.Login = ghID("octocat"), "octocat"
	if _, err := st.SignIn(context.Background(), a, time.Hour); err != nil {
		t.Fatal(err)
	}
	gh := newFakeRefresh(t)
	logs := &logBuf{}
	logger := zerolog.New(logs)
	au := newAuth(AuthConfig{ClientID: testClientID, ClientSecret: testClientSecret, CallbackURL: canonical + "/auth/github/callback",
		Endpoint: oauth2.Endpoint{AuthURL: gh.URL + "/authorize", TokenURL: gh.URL + "/token", AuthStyle: oauth2.AuthStyleInParams}}, nil, st, logger)
	e := &refreshEnv{st: st, gh: gh, logs: logs, now: time.Now()}
	e.tokens = newAccountTokens(st, au.refresh, logger)
	e.tokens.now = func() time.Time { return e.now }
	return e
}

func (e *refreshEnv) grant(t *testing.T) core.AccountGrant {
	t.Helper()
	g, err := e.st.AccountGrant(context.Background(), "octocat")
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// expiring is an App user token ghu_0 with its refresh token ghr_0, the token expiring in left.
func expiring(left time.Duration) core.GitHubAccount {
	now := time.Now()
	return core.GitHubAccount{Token: "ghu_0", RefreshToken: "ghr_0", TokenExpiry: now.Add(left), RefreshExpiry: now.Add(180 * 24 * time.Hour)}
}

// A token about to expire is renewed once; the new grant is stored and used until it nears its end.
func TestAccountTokenRenewsBeforeExpiry(t *testing.T) {
	e := newRefreshEnv(t, expiring(2*time.Minute))
	ctx := context.Background()
	if tok, err := e.tokens.fresh(ctx, "octocat"); err != nil || tok != "ghu_1" {
		t.Fatalf("fresh = %q, %v; want ghu_1", tok, err)
	}
	g := e.grant(t)
	if g.Token != "ghu_1" || g.RefreshToken != "ghr_1" {
		t.Fatalf("stored grant = %q/%q", g.Token, g.RefreshToken)
	}
	if d := time.Until(g.TokenExpiry); d < 7*time.Hour || d > 9*time.Hour {
		t.Fatalf("token expiry in %v, want about 8h", d)
	}
	if d := time.Until(g.RefreshExpiry); d < 180*24*time.Hour || d > 185*24*time.Hour {
		t.Fatalf("refresh expiry in %v, want about 6 months", d)
	}
	if tok, err := e.tokens.fresh(ctx, "octocat"); err != nil || tok != "ghu_1" || e.gh.count() != 1 {
		t.Fatalf("fresh again = %q, %v after %d calls; want ghu_1 without a call", tok, err, e.gh.count())
	}
	for _, s := range []string{"ghu_0", "ghu_1", "ghr_0", "ghr_1"} {
		if strings.Contains(e.logs.String(), s) {
			t.Fatalf("logs leak %s: %s", s, e.logs.String())
		}
	}
}

// A token that does not expire, or one with no refresh token, is used as it is: no call to GitHub.
func TestAccountTokenWithoutExpiryUnchanged(t *testing.T) {
	for name, a := range map[string]core.GitHubAccount{
		"no expiry":        {Token: "gho_plain"},
		"no refresh token": {Token: "gho_plain", TokenExpiry: time.Now().Add(-time.Hour)},
	} {
		t.Run(name, func(t *testing.T) {
			e := newRefreshEnv(t, a)
			if tok, err := e.tokens.fresh(context.Background(), "octocat"); err != nil || tok != "gho_plain" || e.gh.count() != 0 {
				t.Fatalf("fresh = %q, %v after %d calls", tok, err, e.gh.count())
			}
		})
	}
}

// A refresh token GitHub refuses ends in auth, as a refused token does, and is dropped: the
// account is not tried again until it signs in.
func TestAccountTokenRefusedRefresh(t *testing.T) {
	a := expiring(-time.Minute)
	a.RefreshToken = "ghr_revoked"
	e := newRefreshEnv(t, a)
	ctx := context.Background()
	_, err := e.tokens.fresh(ctx, "octocat")
	if re, ok := errors.AsType[*gitsrc.ReadError](err); !ok || re.Reason != gitsrc.ReasonAuth {
		t.Fatalf("fresh = %v, want auth", err)
	}
	if g := e.grant(t); g.RefreshToken != "" || g.Token != "ghu_0" {
		t.Fatalf("grant after refusal = %q/%q, want the token without its refresh token", g.Token, g.RefreshToken)
	}
	if tok, err := e.tokens.fresh(ctx, "octocat"); err != nil || tok != "ghu_0" || e.gh.count() != 1 {
		t.Fatalf("fresh again = %q, %v after %d calls; want the old token, no new call", tok, err, e.gh.count())
	}
	if strings.Contains(e.logs.String(), "ghr_revoked") {
		t.Fatalf("logs leak the refresh token: %s", e.logs.String())
	}
}

// Renewing a token that has not expired yet keeps it when GitHub cannot be reached.
func TestAccountTokenKeptWhileUsable(t *testing.T) {
	e := newRefreshEnv(t, expiring(time.Minute))
	e.gh.Close()
	if tok, err := e.tokens.fresh(context.Background(), "octocat"); err != nil || tok != "ghu_0" {
		t.Fatalf("fresh = %q, %v; want the still valid token", tok, err)
	}
	e.now = e.now.Add(2 * time.Minute)
	_, err := e.tokens.fresh(context.Background(), "octocat")
	if re, ok := errors.AsType[*gitsrc.ReadError](err); !ok || re.Reason != gitsrc.ReasonNetwork {
		t.Fatalf("fresh after expiry = %v, want network", err)
	}
}

// Many requests renewing one account at once call GitHub once, and all get the new token.
func TestAccountTokenConcurrentRenewal(t *testing.T) {
	e := newRefreshEnv(t, expiring(-time.Minute))
	e.gh.delay = 50 * time.Millisecond
	var wg sync.WaitGroup
	got := make([]string, 16)
	errs := make([]error, 16)
	for i := range got {
		wg.Go(func() {
			if i%2 == 0 {
				got[i], errs[i] = e.tokens.fresh(context.Background(), "octocat")
			} else {
				got[i], errs[i] = e.tokens.renew(context.Background(), "octocat", "ghu_0")
			}
		})
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil || got[i] != "ghu_1" {
			t.Fatalf("request %d = %q, %v; want ghu_1", i, got[i], errs[i])
		}
	}
	if n := e.gh.count(); n != 1 {
		t.Fatalf("GitHub refresh calls = %d, want 1", n)
	}
}

// authReader refuses, with auth, every read with a token in refused.
type authReader struct {
	*fakeReader
	refused map[string]bool
}

func (r authReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	if r.refused[src.Token] {
		return "", &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	return r.fakeReader.Probe(ctx, src)
}

// A repository reading with a borrowed sign-in: GitHub's 401 on a token not yet due renews it and
// the read goes on; once the refresh token is refused the repository is unreadable with auth.
func TestRepoReadRenewsRefusedLoginToken(t *testing.T) {
	e := newRefreshEnv(t, expiring(time.Hour))
	ctx := context.Background()
	login := "octocat"
	repo, err := e.st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj/a", TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}
	rd := authReader{fakeReader: newFakeReader(), refused: map[string]bool{"ghu_0": true}}
	mc := NewMergeChecker(e.st, rd, NewBroker(zerolog.Nop()), zerolog.Nop())
	mc.creds.accounts = e.tokens
	r, ok, err := mc.refresh(ctx, repo.Hash)
	if err != nil || !ok || r.ReadStatus != core.ReadOK {
		t.Fatalf("refresh = %s, %v, %v; want readable after renewal", r.ReadStatus, ok, err)
	}
	if probes := rd.probed(); len(probes) != 1 || probes[0].Token != "ghu_1" {
		t.Fatalf("probes = %+v, want one with ghu_1", probes)
	}
	if e.gh.count() != 1 {
		t.Fatalf("GitHub refresh calls = %d, want 1", e.gh.count())
	}

	rd.refused["ghu_1"] = true
	e.gh.mu.Lock()
	e.gh.n = 99 // ghr_1 is no longer live
	e.gh.mu.Unlock()
	r, ok, _ = mc.refresh(ctx, repo.Hash)
	if ok || r.ReadStatus != core.ReadUnreadable || r.LastReadError == nil || !strings.Contains(*r.LastReadError, gitsrc.ReasonAuth) {
		t.Fatalf("refresh with a refused refresh token = %s %v, want unreadable with auth", r.ReadStatus, r.LastReadError)
	}
}

// A sign-in whose answer carries an expiring token stores its refresh token and both expiries,
// sealed; none of it reaches a response or the log.
func TestSignInStoresRefreshToken(t *testing.T) {
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
	e.oauth.grant = `,"expires_in":28800,"refresh_token":"ghr_signin123","refresh_token_expires_in":15897600`
	s := e.signIn(t)
	g, err := e.st.AccountGrant(context.Background(), "octocat")
	if err != nil || g.Token != testAccessToken || g.RefreshToken != "ghr_signin123" {
		t.Fatalf("grant = %q/%q, %v", g.Token, g.RefreshToken, err)
	}
	if d := time.Until(g.TokenExpiry); d < 7*time.Hour || d > 9*time.Hour {
		t.Fatalf("token expiry in %v", d)
	}
	if d := time.Until(g.RefreshExpiry); d < 180*24*time.Hour || d > 185*24*time.Hour {
		t.Fatalf("refresh expiry in %v", d)
	}
	body := e.do(t, req{path: "/api/v1/session", cookies: []*http.Cookie{s}}).Body.String()
	for _, secret := range []string{testAccessToken, "ghr_signin123"} {
		if strings.Contains(body, secret) || strings.Contains(e.logs.String(), secret) {
			t.Fatalf("%s leaks: %s / %s", secret, body, e.logs.String())
		}
	}
}

// A refusal after another server renewed the same grant meanwhile keeps that server's grant and
// answers its token: the refresh token it spent is not taken for a revoked one.
func TestAccountTokenRefusedAfterAnotherRenewal(t *testing.T) {
	e := newRefreshEnv(t, expiring(-time.Minute))
	other := core.AccountGrant{Token: "ghu_9", RefreshToken: "ghr_9", TokenExpiry: time.Now().Add(8 * time.Hour)}
	e.tokens.refresh = func(ctx context.Context, _ string) (*oauth2.Token, error) {
		if _, err := e.st.SetAccountGrant(ctx, "octocat", "ghr_0", other); err != nil {
			t.Error(err)
		}
		return nil, &oauth2.RetrieveError{ErrorCode: "bad_refresh_token"}
	}
	if tok, err := e.tokens.fresh(context.Background(), "octocat"); err != nil || tok != "ghu_9" {
		t.Fatalf("fresh = %q, %v; want the other server's token", tok, err)
	}
	if g := e.grant(t); g.RefreshToken != "ghr_9" {
		t.Fatalf("refresh token after the refusal = %q, want ghr_9 kept", g.RefreshToken)
	}
}
