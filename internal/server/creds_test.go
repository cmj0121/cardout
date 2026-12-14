package server

import (
	"context"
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

// TestRepoCredsBorrowsNoSignInBesideAnInstallation: on a server with many workspaces, a
// workspace that linked an installation reads the repos it does not cover with their own token,
// never with a borrowed sign-in.
func TestRepoCredsBorrowsNoSignInBesideAnInstallation(t *testing.T) {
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
	token := func(c *repoCreds, r core.Repo) string {
		t.Helper()
		u, err := core.ParseRepoURL(*r.URL)
		if err != nil {
			t.Fatal(err)
		}
		tok, err := c.token(ctx, r.Hash, u)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	single := &repoCreds{st: st, app: newAppTokens(&apptest.App{})}
	multi := &repoCreds{st: multiStore{st}, app: single.app}
	for _, c := range []*repoCreds{single, multi} {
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
	tokens := newAppTokens(app)
	var stalled sync.WaitGroup
	stalled.Go(func() { _, _, _ = tokens.forRepo(ctx, 1, "octo/issues") })
	<-app.minting
	done := make(chan struct{})
	go func() {
		defer close(done)
		if tok, covered, err := tokens.forRepo(ctx, 2, "octo/issues"); err != nil || !covered || tok != apptest.InstToken {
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
	tokens := newAppTokens(app)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, covered, err := tokens.forRepo(ctx, 7, "octo/issues"); err != nil || !covered {
				t.Errorf("forRepo = %v %v", covered, err)
			}
		})
	}
	wg.Wait()
	if app.Mints != 1 {
		t.Fatalf("mints = %d, want 1", app.Mints)
	}
}
