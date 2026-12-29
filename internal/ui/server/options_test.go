package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// TestHandlerGuardsTheListener: Handler puts a server behind what Run serves it through: the
// request id, the security headers, the host guard and the mode's gate.
func TestHandlerGuardsTheListener(t *testing.T) {
	local := uitest.Guard(t, zerolog.Nop(), uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t)), uitest.Listen)
	rec := uitest.Do(local, uitest.Req{Path: "/api/version", Host: uitest.Listen, Remote: uitest.Loopback})
	if rec.Code != http.StatusOK || rec.Header().Get("X-Request-Id") == "" || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Errorf("local peer = %d %v, want 200 with the request id and the security headers", rec.Code, rec.Header())
	}
	if rec := uitest.Do(local, uitest.Req{Path: "/api/version", Host: uitest.Listen, Remote: uitest.SvcRemote}); rec.Code != http.StatusNotFound {
		t.Errorf("remote peer in local mode = %d, want the gate's 404", rec.Code)
	}
	if rec := uitest.Do(local, uitest.Req{Path: "/api/version", Host: "evil.example", Remote: uitest.Loopback}); rec.Code != http.StatusForbidden {
		t.Errorf("foreign host = %d, want 403", rec.Code)
	}

	opts := []server.Option{server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken})}
	svc := uitest.Guard(t, zerolog.Nop(), uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), opts...), "0.0.0.0:8080", opts...)
	if rec := uitest.Do(svc, uitest.Req{Path: "/api/v1/repos", Host: uitest.SvcHost, Remote: uitest.SvcRemote}); rec.Code != http.StatusUnauthorized {
		t.Errorf("remote peer in service mode without a credential = %d, want 401", rec.Code)
	}
	rec = uitest.Do(svc, uitest.Req{Path: "/api/v1/repos", Host: uitest.SvcHost, Remote: uitest.SvcRemote, Header: map[string]string{"Authorization": "Bearer " + uitest.SvcToken}})
	if rec.Code != http.StatusOK {
		t.Errorf("remote peer in service mode with the bearer = %d %s, want 200", rec.Code, rec.Body)
	}

	for _, tt := range []struct {
		name, listen string
		opts         []server.Option
	}{
		{"listen address without a port", "127.0.0.1", nil},
		{"public URL that is no URL", uitest.Listen, []server.Option{server.WithPublicURL("://")}},
	} {
		if _, err := server.Handler(http.NotFoundHandler(), tt.listen, zerolog.Nop(), tt.opts...); err == nil {
			t.Errorf("%s: Handler = nil error, want one", tt.name)
		}
	}
}

// TestSignInOptions: WithAuth and WithGitHubAPI give the board GitHub sign-in, and the session
// names the account GitHub answered.
func TestSignInOptions(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	cookie := e.SignIn(t)
	rec := e.Do(t, uitest.Req{Path: "/api/v1/session", Cookies: []*http.Cookie{cookie}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"login":"octocat"`) {
		t.Errorf("session = %d %s, want octocat's", rec.Code, rec.Body)
	}
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/session"}); strings.Contains(rec.Body.String(), `"login":"octocat"`) {
		t.Errorf("session without the cookie = %d %s, want no account", rec.Code, rec.Body)
	}
}

// TestWorkspacesOption: WithWorkspaces sets how many workspaces a login may own; none, or a
// negative count, turns creating them off.
func TestWorkspacesOption(t *testing.T) {
	for _, n := range []int{0, -2} {
		e := uitest.NewWS(t, server.WithWorkspaces(n))
		uitest.WantError(t, e.As(t, e.Owner, "POST", "/api/v1/workspaces", `{"slug":"acme"}`), http.StatusConflict, "quota_exceeded")
	}
	e := uitest.NewWS(t, server.WithWorkspaces(1))
	rec := e.As(t, e.Owner, "POST", "/api/v1/workspaces", `{"slug":"acme"}`)
	uitest.WantError(t, rec, http.StatusConflict, "conflict") // SQLite holds one workspace: past the quota, refused by the store
}

// TestAdminsOption: WithAdmins names the accounts that define plans; another account is refused.
func TestAdminsOption(t *testing.T) {
	api := uitest.GitHub{Accounts: map[string]gitsrc.GitHubUser{"octocat": uitest.Octocat}}
	e := uitest.NewWS(t, server.WithAdmins(uitest.Admins(t, api, "OctoCat")))
	uitest.WantError(t, e.As(t, e.Other, "PUT", "/api/v1/admin/plans/pro", `{"maxRepos":10}`), http.StatusConflict, "forbidden")
	if rec := e.As(t, e.Owner, "PUT", "/api/v1/admin/plans/pro", `{"maxRepos":10}`); rec.Code != http.StatusOK {
		t.Errorf("an admin's plan = %d %s, want 200", rec.Code, rec.Body)
	}
}

// TestBackgroundEndsWithItsContext: the work WithMergeCheck starts, the issue sync of
// WithGitHubAPI included, has returned once its context is done, with and without a WaitGroup.
func TestBackgroundEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t),
		server.WithGitHubAPI(uitest.GitHub{Account: uitest.Octocat}), server.WithWorkerShare(2), server.WithMergeCheck(ctx, &wg))
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("the background work returned before its context was done")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the background work did not return after its context was done")
	}
}

func TestServerRunsTheIssueSync(t *testing.T) {
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := apptest.OpenStoreAt(t, filepath.Join(t.TempDir(), "cardout.db"), sqlstore.WithSecret(box))
	bg := context.Background()
	token := apptest.OwnToken
	repo, err := st.CreateRepo(bg, core.NewRepo{URL: "https://github.com/octo/issues", Token: &token})
	if err != nil {
		t.Fatal(err)
	}
	out, err := st.ImportIssues(bg, repo.Hash, []core.NewIssue{{
		Issue: core.Issue{Number: 4, URL: "https://github.com/octo/issues/issues/4"}, Type: "task", Subject: "crash"}}, apptest.Ada)
	if err != nil {
		t.Fatal(err)
	}
	key := out.Imported[0].Key
	api := apptest.NewIssueAPI()
	ctx, cancel := context.WithCancel(bg)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	h := uitest.NewServer(zerolog.Nop(), st, server.WithGitHubAPI(api), server.WithMergeCheck(ctx, &wg))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/cards/"+key+"/comments", strings.NewReader(`{"text":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("comment = %d %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		api.Mu.Lock()
		n := len(api.Calls)
		api.Mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not sync the comment")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := api.Take(); len(got) != 1 || !strings.HasPrefix(got[0], "comment #4 ") || !strings.HasSuffix(got[0], "\n\nhello") {
		t.Fatalf("calls = %q", got)
	}
}

// TestServerCountsIssueCreates: the creates of the server's issue sync move the counters it was given.
func TestServerCountsIssueCreates(t *testing.T) {
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := apptest.OpenStoreAt(t, filepath.Join(t.TempDir(), "cardout.db"), sqlstore.WithSecret(box))
	bg := context.Background()
	token := apptest.OwnToken
	repo, err := st.CreateRepo(bg, core.NewRepo{URL: "https://github.com/octo/issues", Token: &token})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.SyncRules(bg, repo.Hash, []byte("version: 1\ngithub:\n  issue_sync: all\n"), core.SourceRemote, core.System); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateCard(bg, core.NewCard{Repo: repo.Hash, Type: "task", Subject: "crash"}, apptest.Ada); err != nil {
		t.Fatal(err)
	}
	api := apptest.NewIssueAPI()
	api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	ctx, cancel := context.WithCancel(bg)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	h := uitest.NewServer(zerolog.Nop(), st, server.WithGitHubAPI(api), server.WithMergeCheck(ctx, &wg))
	want := []string{`cardout_issue_creates_total{result="failed"} 1`, "cardout_issues_waiting 1"}
	var body string
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		body = uitest.Do(h, uitest.Req{Method: http.MethodGet, Path: "/metrics"}).Body.String()
		if !slices.ContainsFunc(want, func(line string) bool { return !strings.Contains(body, line+"\n") }) {
			return
		}
	}
	t.Fatalf("metrics lack %q:\n%s", want, body)
}

func TestWithMergeCheckJoinsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), server.WithMergeCheck(ctx, &wg))
	cancel()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("merge check loop not joined after cancel")
	}
}

func TestWithMergeCheckNilWaitGroup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), server.WithMergeCheck(ctx, nil))
}

// TestNoAdminsInLocalMode: outside service mode every signed-in person counts as the owner, so
// without WithAdmins nobody is a CardOut admin there: the admin API answers forbidden.
func TestNoAdminsInLocalMode(t *testing.T) {
	e := uitest.NewWS(t)
	e.AddWorkspace(t, "acme", map[string]string{"hubot": "owner"})
	for _, ck := range []*http.Cookie{e.Owner, e.Other} {
		uitest.WantError(t, e.As(t, ck, "PUT", "/api/v1/admin/plans/pro", `{"maxRepos":10}`), http.StatusConflict, "forbidden")
		uitest.WantError(t, e.As(t, ck, "PUT", "/api/v1/admin/w/acme/plan", `{"plan":"unlimited"}`), http.StatusConflict, "forbidden")
		uitest.WantError(t, e.As(t, ck, "GET", "/api/v1/admin/audit", ""), http.StatusConflict, "forbidden")
	}
}
