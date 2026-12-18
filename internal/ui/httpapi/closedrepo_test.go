package httpapi_test

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// closedAPI is uitest.Octocat's GitHub, an admin of octo with installation 7, recording the
// repository of every RepoInfo and RepoIssues.
type closedAPI struct {
	installAPI
	refuse bool // RepoInfo answers that the sign-in has no access
	mu     sync.Mutex
	calls  []string
}

func (f *closedAPI) RepoInfo(_ context.Context, _, fullName string) (gitsrc.UserRepo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "info "+fullName)
	if f.refuse {
		return gitsrc.UserRepo{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	return gitsrc.UserRepo{FullName: fullName, URL: "https://github.com/" + fullName}, nil
}

func (f *closedAPI) RepoIssues(_ context.Context, _, fullName string) ([]gitsrc.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "issues "+fullName)
	return nil, nil
}

func (f *closedAPI) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	got := f.calls
	f.calls = nil
	return got
}

// TestClosedRepoRoutes: no route reaches the remote of a repository no admin approved. A refresh and
// an issue import answer not_approved; a patch, a link of a sign-in, an import and a GitHub App
// link succeed and leave it unread.
func TestClosedRepoRoutes(t *testing.T) {
	for _, state := range []string{core.ReviewPending, core.ReviewRejected} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			loop, stop := context.WithCancel(ctx)
			var wg sync.WaitGroup
			api := &closedAPI{installAPI: installAPI{GitHub: uitest.GitHub{Account: uitest.Octocat}, admins: map[string]bool{"octo": true},
				installs: []gitsrc.UserInstallation{{ID: 7, Account: "octo", AccountID: 9919, AccountType: "Organization"}}}}
			app := &apptest.App{}
			rd := &apptest.CountingReader{Reader: apptest.NewReader()}
			auth := uitest.NewAuth(t, api, server.WithReader(rd), server.WithGitHubApp(app, "whsec_test"), server.WithMergeCheck(loop, &wg))
			t.Cleanup(func() { stop(); wg.Wait() })
			e := &installEnv{Auth: auth, api: &api.installAPI, app: app, cookie: auth.SignIn(t)}

			repo, err := e.St.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/issues", Pending: true})
			if err != nil {
				t.Fatal(err)
			}
			apptest.Review(t, e.DBPath, repo.Hash, state)
			path := "/api/v1/repos/" + repo.Hash
			patch := func(body string) *installRec {
				rec := e.Do(t, uitest.Req{Method: "PATCH", Path: path, Origin: uitest.Canonical, Body: body, Cookies: []*http.Cookie{e.cookie}})
				return &installRec{code: rec.Code, body: rec.Body.String()}
			}
			ok := func(what string, rec *installRec) {
				t.Helper()
				if rec.code != http.StatusOK {
					t.Errorf("%s = %d %s", what, rec.code, rec.body)
				}
			}

			wantInstallCode(t, e.post(t, path+"/refresh", ""), http.StatusLocked, "not_approved")
			ok("patch the URL", patch(`{"url":"https://github.com/octo/issues"}`))
			ok("set a token", patch(`{"token":"ghp_x"}`))
			ok("drop the token", patch(`{"token":null}`))
			if got := api.take(); len(got) != 0 {
				t.Errorf("GitHub calls of the patches = %q, want none", got)
			}
			ok("link the sign-in", e.post(t, path+"/link-login", ""))
			if got := api.take(); len(got) != 0 {
				t.Errorf("GitHub calls of the link = %q, want none", got)
			}
			wantInstallCode(t, e.post(t, path+"/issues/import", ""), http.StatusLocked, "not_approved")
			if got := api.take(); len(got) != 0 {
				t.Errorf("GitHub calls of the issue import = %q, want none", got)
			}
			ok("drop the link", patch(`{"token":null}`))
			// the picker asks GitHub for the repository with the member's own sign-in, then links it
			ok("import", e.post(t, "/api/v1/github/import", `{"repos":["octo/issues"]}`))
			if got := api.take(); len(got) != 1 || got[0] != "info octo/issues" {
				t.Errorf("GitHub calls of the import = %q", got)
			}
			ok("link the GitHub App", e.link(t, "/api/v1", 7, e.start(t, "/api/v1")))
			stop()
			wg.Wait() // the background reads are over

			r, err := store.FindRepo(ctx, e.St, repo.Hash)
			if err != nil || r.Review != state || r.TokenSource != core.TokenFromLogin || r.ReadStatus != core.ReadUnknown || r.LastReadAt != nil {
				t.Errorf("repository = %+v, %v, want it linked and unread", r, err)
			}
			if n := rd.Reads.Load(); n != 0 || app.Mints != 0 {
				t.Errorf("remote reads = %d, installation tokens = %d, want none", n, app.Mints)
			}
		})
	}
}

// TestLinkLoginReview: linking a sign-in to a repository no admin approved asks GitHub nothing and
// stores the link, even one GitHub would refuse; once the repository is approved the server reads
// it with that sign-in, and a link is checked against GitHub first, as it always was.
func TestLinkLoginReview(t *testing.T) {
	const url = "https://github.com/octo/issues"
	for _, state := range []string{core.ReviewPending, core.ReviewRejected, core.ReviewApproved} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			api := &closedAPI{installAPI: installAPI{GitHub: uitest.GitHub{Account: uitest.Octocat}}, refuse: true}
			inner := apptest.NewReader()
			rd := &apptest.CountingReader{Reader: inner}
			auth := uitest.NewAuth(t, api, server.WithReader(rd))
			e := &installEnv{Auth: auth, api: &api.installAPI, cookie: auth.SignIn(t)}
			repo, err := e.St.CreateRepo(ctx, core.NewRepo{URL: url})
			if err != nil {
				t.Fatal(err)
			}
			apptest.Review(t, e.DBPath, repo.Hash, state)
			path := "/api/v1/repos/" + repo.Hash
			source := func() string {
				t.Helper()
				r, err := store.FindRepo(ctx, e.St, repo.Hash)
				if err != nil {
					t.Fatal(err)
				}
				return r.TokenSource
			}

			if state == core.ReviewApproved {
				wantInstallCode(t, e.post(t, path+"/link-login", ""), http.StatusBadRequest, "invalid")
				if got := api.take(); len(got) != 1 || got[0] != "info octo/issues" || source() != core.TokenNone {
					t.Fatalf("a refused link: GitHub calls = %q, token source = %s, want one call and no link", got, source())
				}
				api.refuse = false
				if rec := e.post(t, path+"/link-login", ""); rec.code != http.StatusOK {
					t.Fatalf("link = %d %s", rec.code, rec.body)
				}
				if got := api.take(); len(got) != 1 || source() != core.TokenFromLogin {
					t.Fatalf("a link: GitHub calls = %q, token source = %s, want one call and the link", got, source())
				}
				return
			}

			if rec := e.post(t, path+"/link-login", ""); rec.code != http.StatusOK {
				t.Fatalf("link = %d %s", rec.code, rec.body)
			}
			if got := api.take(); len(got) != 0 || rd.Reads.Load() != 0 || source() != core.TokenFromLogin {
				t.Fatalf("a link before the approval: GitHub calls = %q, remote reads = %d, token source = %s, want no call, no read and the link",
					got, rd.Reads.Load(), source())
			}

			apptest.Review(t, e.DBPath, repo.Hash, core.ReviewApproved)
			if rec := e.post(t, path+"/refresh", ""); rec.code != http.StatusOK {
				t.Fatalf("refresh once approved = %d %s", rec.code, rec.body)
			}
			inner.Mu.Lock()
			probes := inner.Probes
			inner.Mu.Unlock()
			if len(probes) == 0 || probes[len(probes)-1].Token != apptest.AccessToken {
				t.Fatalf("reads once approved = %+v, want one with the linked sign-in's token", probes)
			}
		})
	}
}
