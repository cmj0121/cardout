package repocreds

import (
	"context"
	"errors"
	"strings"
	"sync"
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
)

// refreshEnv is a store with octocat signed in and the AccountTokens renewing its token through
// an apptest.Refresh, on a clock the test sets.
type refreshEnv struct {
	st     store.Store
	gh     *apptest.Refresh
	tokens *AccountTokens
	logs   *apptest.LogBuf
	now    time.Time
}

func newRefreshEnv(t *testing.T, a core.GitHubAccount) *refreshEnv {
	t.Helper()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db", sqlstore.WithSecret(box))
	a.UserID, a.Login = 583231, "octocat"
	if _, err := st.SignIn(context.Background(), a, time.Hour); err != nil {
		t.Fatal(err)
	}
	gh := apptest.NewRefresh(t)
	logs := &apptest.LogBuf{}
	e := &refreshEnv{st: st, gh: gh, logs: logs, now: time.Now()}
	e.tokens = NewAccountTokens(st, gh.Exchange, zerolog.New(logs), nil)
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

// A token about to expire is renewed once; the new grant is stored and used until it nears its end.
func TestAccountTokenRenewsBeforeExpiry(t *testing.T) {
	e := newRefreshEnv(t, apptest.Expiring(2*time.Minute))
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
	if tok, err := e.tokens.fresh(ctx, "octocat"); err != nil || tok != "ghu_1" || e.gh.Count() != 1 {
		t.Fatalf("fresh again = %q, %v after %d calls; want ghu_1 without a call", tok, err, e.gh.Count())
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
			if tok, err := e.tokens.fresh(context.Background(), "octocat"); err != nil || tok != "gho_plain" || e.gh.Count() != 0 {
				t.Fatalf("fresh = %q, %v after %d calls", tok, err, e.gh.Count())
			}
		})
	}
}

// A refresh token GitHub refuses ends in auth, as a refused token does, and is dropped: the
// account is not tried again until it signs in.
func TestAccountTokenRefusedRefresh(t *testing.T) {
	a := apptest.Expiring(-time.Minute)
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
	if tok, err := e.tokens.fresh(ctx, "octocat"); err != nil || tok != "ghu_0" || e.gh.Count() != 1 {
		t.Fatalf("fresh again = %q, %v after %d calls; want the old token, no new call", tok, err, e.gh.Count())
	}
	if strings.Contains(e.logs.String(), "ghr_revoked") {
		t.Fatalf("logs leak the refresh token: %s", e.logs.String())
	}
}

// Renewing a token that has not expired yet keeps it when GitHub cannot be reached.
func TestAccountTokenKeptWhileUsable(t *testing.T) {
	e := newRefreshEnv(t, apptest.Expiring(time.Minute))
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
	e := newRefreshEnv(t, apptest.Expiring(-time.Minute))
	e.gh.Delay = 50 * time.Millisecond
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
	if n := e.gh.Count(); n != 1 {
		t.Fatalf("GitHub refresh calls = %d, want 1", n)
	}
}

// A refusal after another server renewed the same grant meanwhile keeps that server's grant and
// answers its token: the refresh token it spent is not taken for a revoked one.
func TestAccountTokenRefusedAfterAnotherRenewal(t *testing.T) {
	e := newRefreshEnv(t, apptest.Expiring(-time.Minute))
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

// A user deactivated while GitHub answers a renewal: the new grant is stored, as the old one is
// spent, but no token is handed out, however the renewal ended. Reactivated, the stored one answers.
func TestAccountTokenDeactivatedMidRenewal(t *testing.T) {
	ctx := context.Background()
	for name, answer := range map[string]error{
		"renewed":     nil,
		"refused":     &oauth2.RetrieveError{ErrorCode: "bad_refresh_token"},
		"unreachable": errors.New("no route"),
	} {
		t.Run(name, func(t *testing.T) {
			e := newRefreshEnv(t, apptest.Expiring(time.Minute)) // still usable when the renewal fails
			e.tokens.refresh = func(ctx context.Context, _ string) (*oauth2.Token, error) {
				if _, err := e.st.DeactivateUser(ctx, 583231); err != nil {
					t.Error(err)
				}
				if answer != nil {
					return nil, answer
				}
				return &oauth2.Token{AccessToken: "ghu_1", RefreshToken: "ghr_1", Expiry: time.Now().Add(8 * time.Hour)}, nil
			}
			if tok, err := e.tokens.fresh(ctx, "octocat"); tok != "" || core.CodeOf(err) != core.NotFound {
				t.Fatalf("fresh = %q, %v; want no token", tok, err)
			}
			if tok, err := e.tokens.renew(ctx, "octocat", "ghu_0"); tok != "" || core.CodeOf(err) != core.NotFound {
				t.Fatalf("renew once deactivated = %q, %v; want no token", tok, err)
			}
			if _, err := e.st.ReactivateUser(ctx, 583231); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"renewed": "ghr_1", "refused": "", "unreachable": "ghr_0"}[name]
			if g := e.grant(t); g.RefreshToken != want {
				t.Fatalf("stored refresh token = %q, want %q", g.RefreshToken, want)
			}
		})
	}
}

// A repository whose account is deactivated while its token is picked reads anonymously.
func TestPickerAnonymousOnceDeactivated(t *testing.T) {
	ctx := context.Background()
	e := newRefreshEnv(t, apptest.Expiring(-time.Minute))
	login := "octocat"
	r, err := e.st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/borrowed", TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}
	e.tokens.refresh = func(ctx context.Context, _ string) (*oauth2.Token, error) {
		_, err := e.st.DeactivateUser(ctx, 583231)
		return &oauth2.Token{AccessToken: "ghu_1", RefreshToken: "ghr_1", Expiry: time.Now().Add(8 * time.Hour)}, err
	}
	u, err := core.ParseRepoURL(*r.URL)
	if err != nil {
		t.Fatal(err)
	}
	p := New(e.st, nil, e.tokens)
	for _, when := range []string{"while its token is renewed", "afterwards"} {
		if tok, _, err := p.TokenOf(ctx, r.Hash, u); err != nil || tok != "" {
			t.Fatalf("TokenOf deactivated %s = %q, %v; want none", when, tok, err)
		}
	}
	if tok, ok := p.RenewLogin(ctx, r.Hash, "ghu_0"); ok {
		t.Fatalf("RenewLogin of a deactivated account = %q, want none", tok)
	}
	if _, err := e.st.ReactivateUser(ctx, 583231); err != nil {
		t.Fatal(err)
	}
	if tok, _, err := p.TokenOf(ctx, r.Hash, u); err != nil || tok != "ghu_1" {
		t.Fatalf("TokenOf reactivated = %q, %v; want the renewed token", tok, err)
	}
}
