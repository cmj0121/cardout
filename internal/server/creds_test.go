package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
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
	st := openStoreAt(t, t.TempDir()+"/cardout.db", store.WithSecret(box))
	if _, err := st.SignIn(ctx, store.GitHubAccount{UserID: 583231, Login: "octocat", Name: "o", Token: testAccessToken}, time.Hour); err != nil {
		t.Fatal(err)
	}
	login := "octocat"
	borrowed, err := st.CreateRepo(ctx, store.NewRepo{URL: "https://github.com/octo/borrowed", TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}
	own := ownToken
	owned, err := st.CreateRepo(ctx, store.NewRepo{URL: "https://github.com/octo/owned", Token: &own})
	if err != nil {
		t.Fatal(err)
	}
	covered, err := st.CreateRepo(ctx, store.NewRepo{URL: "https://github.com/octo/issues", TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}
	token := func(c *repoCreds, r store.Repo) string {
		t.Helper()
		u, err := store.ParseRepoURL(*r.URL)
		if err != nil {
			t.Fatal(err)
		}
		tok, err := c.token(ctx, r.Hash, u)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	single := &repoCreds{st: st, app: newAppTokens(&fakeApp{})}
	multi := &repoCreds{st: multiStore{st}, app: single.app}
	for _, c := range []*repoCreds{single, multi} {
		if got := token(c, borrowed); got != testAccessToken {
			t.Fatalf("before any installation = %q", got)
		}
	}
	if _, err := st.LinkInstallation(ctx, store.DefaultWorkspace, store.Installation{ID: 7, Account: "octo"}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"single borrowed": testAccessToken, "multi borrowed": "", "multi owned": ownToken, "multi covered": instToken} {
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
