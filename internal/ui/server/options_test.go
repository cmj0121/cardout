package server_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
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

// TestAdminsOption: WithAdmins names the logins that define plans; another login is refused.
func TestAdminsOption(t *testing.T) {
	e := uitest.NewWS(t, server.WithAdmins([]string{"OctoCat"}))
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
