package repocreds

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// multiStore is st on a server that holds many workspaces.
type multiStore struct{ store.Store }

func (multiStore) MultiWorkspace() bool { return true }

// TestPickerBorrowsNoSignInBesideAnInstallation: on a server with many workspaces, a
// workspace that linked an installation reads the repos it does not cover with their own token,
// never with a borrowed sign-in.
func TestPickerBorrowsNoSignInBesideAnInstallation(t *testing.T) {
	ctx := context.Background()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db", sqlstore.WithSecret(box))
	if _, err := st.SignIn(ctx, core.GitHubAccount{UserID: 583231, Login: "octocat", Name: "o", Token: apptest.AccessToken}, time.Hour); err != nil {
		t.Fatal(err)
	}
	login := "octocat"
	borrowed, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/borrowed", TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}
	own := apptest.OwnToken
	owned, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/owned", Token: &own})
	if err != nil {
		t.Fatal(err)
	}
	covered, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/issues", TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}
	token := func(c *Picker, r core.Repo) string {
		t.Helper()
		u, err := core.ParseRepoURL(*r.URL)
		if err != nil {
			t.Fatal(err)
		}
		tok, _, err := c.TokenOf(ctx, r.Hash, u)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	single := New(st, NewAppTokens(&apptest.App{}), nil)
	multi := New(multiStore{st}, single.app, nil)
	for _, c := range []*Picker{single, multi} {
		if got := token(c, borrowed); got != apptest.AccessToken {
			t.Fatalf("before any installation = %q", got)
		}
	}
	if _, err := st.LinkInstallation(ctx, core.DefaultWorkspace, core.Installation{ID: 7, Account: "octo"}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"single borrowed": apptest.AccessToken, "multi borrowed": "", "multi owned": apptest.OwnToken, "multi covered": apptest.InstToken} {
		c, r := single, borrowed
		if strings.HasPrefix(name, "multi") {
			c = multi
		}
		switch {
		case strings.HasSuffix(name, "owned"):
			r = owned
		case strings.HasSuffix(name, "covered"):
			r = covered
		}
		if got := token(c, r); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// deactivatingStore deactivates octocat right after a repository's token is read.
type deactivatingStore struct{ store.Store }

func (s deactivatingStore) RepoToken(ctx context.Context, hash string) (string, error) {
	tok, err := s.Store.RepoToken(ctx, hash)
	if err == nil {
		_, err = s.DeactivateUser(ctx, 583231)
	}
	return tok, err
}

// TestPickerDeactivatedAfterTokenRead: a borrowed token read just before its account is deactivated
// is not handed out, nor one a workspace with an installation does not borrow at all; a repository's
// own token still is.
func TestPickerDeactivatedAfterTokenRead(t *testing.T) {
	ctx := context.Background()
	for name, linked := range map[string]bool{"no installation": false, "beside an installation": true} {
		t.Run(name, func(t *testing.T) {
			e := newRefreshEnv(t, core.GitHubAccount{Token: "ghu_0"})
			login, own := "octocat", apptest.OwnToken
			p := New(deactivatingStore{e.st}, nil, e.tokens)
			if linked {
				p = New(multiStore{deactivatingStore{e.st}}, NewAppTokens(&apptest.App{}), nil)
				if _, err := e.st.LinkInstallation(ctx, core.DefaultWorkspace, core.Installation{ID: 7, Account: "octo"}); err != nil {
					t.Fatal(err)
				}
			}
			for _, tc := range []struct {
				in   core.NewRepo
				want string
			}{
				{core.NewRepo{URL: "https://github.com/octo/borrowed", TokenLogin: &login}, ""},
				{core.NewRepo{URL: "https://github.com/octo/owned", Token: &own}, own},
			} {
				r, err := e.st.CreateRepo(ctx, tc.in)
				if err != nil {
					t.Fatal(err)
				}
				u, err := core.ParseRepoURL(*r.URL)
				if err != nil {
					t.Fatal(err)
				}
				if tok, _, err := p.TokenOf(ctx, r.Hash, u); err != nil || tok != tc.want {
					t.Errorf("TokenOf %s = %q, %v; want %q", tc.in.URL, tok, err, tc.want)
				}
			}
		})
	}
}

// stallApp mints installation 1's token only once release closes; any other mints at once.
type stallApp struct {
	apptest.App
	minting chan struct{} // receives when installation 1's mint starts
	release chan struct{}
}

func (s *stallApp) InstallationToken(ctx context.Context, id int64) (gitsrc.InstallationToken, error) {
	if id == 1 {
		s.minting <- struct{}{}
		<-s.release
	}
	return s.App.InstallationToken(ctx, 7)
}

// TestAppTokensMintPerInstallation: a token mint stalled for one installation does not hold
// back another installation's token.
func TestAppTokensMintPerInstallation(t *testing.T) {
	ctx := context.Background()
	app := &stallApp{minting: make(chan struct{}), release: make(chan struct{})}
	tokens := NewAppTokens(app)
	var stalled sync.WaitGroup
	stalled.Go(func() { _, _, _ = tokens.ForRepo(ctx, 1, "octo/issues") })
	<-app.minting
	done := make(chan struct{})
	go func() {
		defer close(done)
		if tok, covered, err := tokens.ForRepo(ctx, 2, "octo/issues"); err != nil || !covered || tok != apptest.InstToken {
			t.Errorf("installation 2 = %q %v %v", tok, covered, err)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		close(app.release)
		t.Fatal("installation 2 waited on installation 1's stalled mint")
	}
	close(app.release)
	stalled.Wait()
}

// TestAppTokensMintOncePerInstallation: callers asking for one installation's token at once
// share a single mint.
func TestAppTokensMintOncePerInstallation(t *testing.T) {
	ctx := context.Background()
	app := &apptest.App{}
	tokens := NewAppTokens(app)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, covered, err := tokens.ForRepo(ctx, 7, "octo/issues"); err != nil || !covered {
				t.Errorf("ForRepo = %v %v", covered, err)
			}
		})
	}
	wg.Wait()
	if app.Mints != 1 {
		t.Fatalf("mints = %d, want 1", app.Mints)
	}
}

// TestAppTokensPause: a pause holds until its end and no shorter one cuts it; it ends on its own,
// and one that names no end lasts appPauseDefault.
func TestAppTokensPause(t *testing.T) {
	tokens := NewAppTokens(&apptest.App{})
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	tokens.now = func() time.Time { return now }
	if got := tokens.PausedUntil(7); !got.IsZero() {
		t.Fatalf("pause before any = %v", got)
	}
	until := now.Add(time.Hour)
	tokens.Pause(7, until)
	tokens.Pause(7, now.Add(time.Minute))
	if got := tokens.PausedUntil(7); !got.Equal(until) {
		t.Fatalf("installation 7 paused until %v, want %v", got, until)
	}
	if got := tokens.PausedUntil(9); !got.IsZero() {
		t.Fatalf("another installation paused until %v", got)
	}
	now = until.Add(time.Second)
	if got := tokens.PausedUntil(7); !got.IsZero() {
		t.Fatalf("pause after its end = %v", got)
	}
	tokens.Pause(9, time.Time{})
	if got := tokens.PausedUntil(9); !got.Equal(now.Add(appPauseDefault)) {
		t.Fatalf("pause without an end = %v", got)
	}
}

// TestAppTokensForget: a forgotten token is minted again, with the repositories it covers read
// anew; an installation GitHub does not know mints nothing and answers its failure.
func TestAppTokensForget(t *testing.T) {
	ctx := context.Background()
	app := &apptest.App{}
	tokens := NewAppTokens(app)
	for range 2 {
		if tok, covered, err := tokens.ForRepo(ctx, 7, "Octo/Issues"); err != nil || !covered || tok != apptest.InstToken {
			t.Fatalf("ForRepo = %q %v %v", tok, covered, err)
		}
	}
	if _, covered, err := tokens.ForRepo(ctx, 7, "octo/elsewhere"); err != nil || covered {
		t.Fatalf("an uncovered repository = %v %v", covered, err)
	}
	if app.Mints != 1 {
		t.Fatalf("mints = %d, want 1", app.Mints)
	}
	tokens.Forget(7)
	if _, covered, err := tokens.ForRepo(ctx, 7, "octo/issues"); err != nil || !covered || app.Mints != 2 {
		t.Fatalf("after Forget = %v %v with %d mints, want a second mint", covered, err, app.Mints)
	}
	_, _, err := tokens.ForRepo(ctx, 8, "octo/issues")
	if e, ok := errors.AsType[*gitsrc.ReadError](err); !ok || e.Reason != gitsrc.ReasonNotFound {
		t.Fatalf("an unknown installation = %v", err)
	}
}

// TestPickerRateLimitPausesItsInstallation: GitHub's rate limit on an installation's token
// answers rate_limited for its repositories until it ends, without minting a token; any other
// failure, or a token of no installation, pauses nothing.
func TestPickerRateLimitPausesItsInstallation(t *testing.T) {
	ctx := context.Background()
	st := apptest.OpenStore(t)
	repo, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/issues"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.LinkInstallation(ctx, core.DefaultWorkspace, core.Installation{ID: 7, Account: "octo"}); err != nil {
		t.Fatal(err)
	}
	u, err := core.ParseRepoURL(*repo.URL)
	if err != nil {
		t.Fatal(err)
	}
	app := &apptest.App{}
	c := New(st, NewAppTokens(app), nil)
	until := time.Now().Add(time.Hour)
	limited := &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited, Until: until}
	c.RateLimited(0, limited)
	c.RateLimited(7, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork})
	New(st, nil, nil).RateLimited(7, limited)
	if tok, inst, err := c.TokenOf(ctx, repo.Hash, u); err != nil || tok != apptest.InstToken || inst != 7 {
		t.Fatalf("before the rate limit = %q from %d, %v", tok, inst, err)
	}
	c.RateLimited(7, limited)
	tok, inst, err := c.TokenOf(ctx, repo.Hash, u)
	e, ok := errors.AsType[*gitsrc.ReadError](err)
	if !ok || e.Reason != gitsrc.ReasonRateLimited || !e.Until.Equal(until) || tok != "" || inst != 7 {
		t.Fatalf("while paused = %q from %d, %v", tok, inst, err)
	}
	if app.Mints != 1 {
		t.Fatalf("mints = %d; the paused installation was asked again", app.Mints)
	}
	// a repository that is not on GitHub never asks the App
	other, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://example.invalid/o/r"})
	if err != nil {
		t.Fatal(err)
	}
	ou, err := core.ParseRepoURL(*other.URL)
	if err != nil {
		t.Fatal(err)
	}
	if tok, inst, err := c.TokenOf(ctx, other.Hash, ou); err != nil || tok != "" || inst != 0 {
		t.Fatalf("a repository elsewhere = %q from %d, %v", tok, inst, err)
	}
}

// TestPickerRenewsBorrowedSignIn: a repository borrowing a member's sign-in reads with that
// account's token, renewed when it is about to expire, and gets another once GitHub refused it;
// a repository with a token of its own, or a server without sign-in, has none to renew.
func TestPickerRenewsBorrowedSignIn(t *testing.T) {
	ctx := context.Background()
	e := newRefreshEnv(t, apptest.Expiring(time.Minute))
	login, own := "octocat", apptest.OwnToken
	borrowed, err := e.st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/borrowed", TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}
	owned, err := e.st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/owned", Token: &own})
	if err != nil {
		t.Fatal(err)
	}
	u, err := core.ParseRepoURL(*borrowed.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := New(e.st, nil, e.tokens)
	if tok, inst, err := c.TokenOf(ctx, borrowed.Hash, u); err != nil || tok != "ghu_1" || inst != 0 {
		t.Fatalf("an expiring borrowed token = %q from %d, %v; want it renewed", tok, inst, err)
	}
	if tok, ok := c.RenewLogin(ctx, borrowed.Hash, "ghu_1"); !ok || tok != "ghu_2" {
		t.Fatalf("RenewLogin = %q, %v; want ghu_2", tok, ok)
	}
	if tok, ok := c.RenewLogin(ctx, borrowed.Hash, "ghu_1"); !ok || tok != "ghu_2" || e.gh.Count() != 2 {
		t.Fatalf("RenewLogin of an older token = %q, %v after %d refreshes; want the stored ghu_2", tok, ok, e.gh.Count())
	}
	if tok, ok := c.RenewLogin(ctx, owned.Hash, apptest.OwnToken); ok {
		t.Fatalf("a repository's own token renewed to %q", tok)
	}
	if tok, ok := c.RenewLogin(ctx, "NOPE0000", "x"); ok {
		t.Fatalf("an unknown repository renewed to %q", tok)
	}
	if tok, ok := New(e.st, nil, nil).RenewLogin(ctx, borrowed.Hash, "ghu_2"); ok {
		t.Fatalf("a server without sign-in renewed to %q", tok)
	}
	// without sign-in the borrowed token is read as stored
	if tok, _, err := New(e.st, nil, nil).TokenOf(ctx, borrowed.Hash, u); err != nil || tok != "ghu_2" {
		t.Fatalf("without sign-in = %q, %v", tok, err)
	}
}

// TestPickerRefusesClosed: a repository no admin approved gets no token of any source, and GitHub
// is asked for none: neither a renewed sign-in nor an installation's.
func TestPickerRefusesClosed(t *testing.T) {
	ctx := context.Background()
	e := newRefreshEnv(t, apptest.Expiring(time.Minute))
	login, own := "octocat", apptest.OwnToken
	app := &apptest.App{}
	if _, err := e.st.LinkInstallation(ctx, core.DefaultWorkspace, core.Installation{ID: 7, Account: "octo"}); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]core.NewRepo{
		"own token":    {URL: "https://github.com/octo/owned", Token: &own},
		"sign-in":      {URL: "https://github.com/octo/borrowed", TokenLogin: &login},
		"installation": {URL: "https://github.com/octo/issues"},
		"anonymous":    {URL: "https://example.com/octo/other"},
	} {
		in.Pending = true
		r, err := e.st.CreateRepo(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		u, err := core.ParseRepoURL(*r.URL)
		if err != nil {
			t.Fatal(err)
		}
		if tok, inst, err := New(e.st, NewAppTokens(app), e.tokens).TokenOf(ctx, r.Hash, u); core.CodeOf(err) != core.NotApproved || tok != "" || inst != 0 {
			t.Errorf("%s = %q from %d, %v, want not_approved", name, tok, inst, err)
		}
	}
	if app.Mints != 0 || e.gh.Count() != 0 {
		t.Errorf("minted %d installation tokens and renewed %d sign-ins, want none", app.Mints, e.gh.Count())
	}
}

// linkingApp lends the repository octocat's sign-in, in place of its own token, while its
// installation's repositories are listed.
type linkingApp struct {
	*apptest.App
	link func()
}

func (a linkingApp) InstallationRepos(ctx context.Context, token string) ([]string, error) {
	a.link()
	return a.App.InstallationRepos(ctx, token)
}

// TestPickerLinkedWhileMinting: a sign-in linked while the installation's token is minted is taken for
// a borrowed one: its token is not handed out once its account is deactivated.
func TestPickerLinkedWhileMinting(t *testing.T) {
	ctx := context.Background()
	e := newRefreshEnv(t, core.GitHubAccount{Token: "ghu_0"})
	own := apptest.OwnToken
	r, err := e.st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/elsewhere", Token: &own})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.LinkInstallation(ctx, core.DefaultWorkspace, core.Installation{ID: 7, Account: "octo"}); err != nil {
		t.Fatal(err)
	}
	u, err := core.ParseRepoURL(*r.URL)
	if err != nil {
		t.Fatal(err)
	}
	app := linkingApp{App: &apptest.App{}, link: func() {
		for _, p := range []core.RepoPatch{{SetToken: true}, {SetTokenLogin: true, TokenLogin: "octocat"}} {
			if _, err := e.st.UpdateRepo(ctx, r.Hash, p); err != nil {
				t.Error(err)
			}
		}
	}}
	if tok, _, err := New(deactivatingStore{e.st}, NewAppTokens(app), e.tokens).TokenOf(ctx, r.Hash, u); err != nil || tok != "" {
		t.Fatalf("TokenOf = %q, %v, want none of a deactivated account", tok, err)
	}
}
