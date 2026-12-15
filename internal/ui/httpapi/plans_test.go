package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

func planOf(t *testing.T, rec *httptest.ResponseRecorder) core.WorkspacePlan {
	t.Helper()
	var wp core.WorkspacePlan
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &wp) != nil {
		t.Fatalf("plan = %d %s", rec.Code, rec.Body)
	}
	return wp
}

// TestAdminPlansAPI: only a CARDOUT_ADMINS login on the board defines plans and puts a
// workspace on one; a workspace's owner may not, and every member reads its plan.
func TestAdminPlansAPI(t *testing.T) {
	e := uitest.NewWS(t, server.WithGitHubAPI(memberAPI), server.WithAdmins(uitest.Admins(t, memberAPI, "OctoCat")))
	e.AddWorkspace(t, "acme", map[string]string{"hubot": "owner"})

	// the workspace's owner, and anyone without a board session, is refused
	for _, r := range []struct {
		cookie       *http.Cookie
		method, path string
		body         string
	}{
		{e.Other, "PUT", "/api/v1/admin/w/acme/plan", `{"plan":"unlimited"}`},
		{e.Other, "PUT", "/api/v1/admin/plans/pro", `{"maxRepos":10}`},
		{nil, "PUT", "/api/v1/admin/w/acme/plan", `{"plan":"unlimited"}`},
		{nil, "PUT", "/api/v1/admin/plans/pro", `{"maxRepos":10}`},
	} {
		uitest.WantError(t, e.As(t, r.cookie, r.method, r.path, r.body), http.StatusConflict, "forbidden")
	}

	rec := e.As(t, e.Owner, "PUT", "/api/v1/admin/plans/pro", `{"maxRepos":10,"maxMembers":5,"maxCards":null}`)
	var p core.Plan
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Name != "pro" || *p.MaxRepos != 10 || p.MaxCards != nil {
		t.Fatalf("set plan = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, e.As(t, e.Owner, "PUT", "/api/v1/admin/plans/free", `{"maxRepos":10}`), http.StatusConflict, "conflict")
	uitest.WantError(t, e.As(t, e.Owner, "PUT", "/api/v1/admin/plans/pro", `{"maxRepos":-1}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, e.As(t, e.Owner, "PUT", "/api/v1/admin/plans/pro", `{"seats":1}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, e.As(t, e.Owner, "PUT", "/api/v1/admin/w/acme/plan", `{"plan":"gold"}`), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.As(t, e.Owner, "PUT", "/api/v1/admin/w/acme/plan", `{"plan":1}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, e.As(t, e.Owner, "PUT", "/api/v1/admin/w/nowhere/plan", `{"plan":"pro"}`), http.StatusNotFound, "not_found")

	if wp := planOf(t, e.As(t, e.Owner, "PUT", "/api/v1/admin/w/acme/plan", `{"plan":"pro"}`)); wp.Workspace != "acme" || wp.Plan.Name != "pro" {
		t.Fatalf("assigned %+v", wp)
	}
	// any member reads the plan, its usage and state
	if wp := planOf(t, e.As(t, e.Other, "GET", "/api/v1/w/acme/plan", "")); wp.Plan.Name != "pro" || wp.Usage.Members != 1 || wp.State != "ok" {
		t.Fatalf("acme plan %+v", wp)
	}
	if wp := planOf(t, e.As(t, nil, "GET", "/api/v1/plan", "")); wp.Workspace != "default" || wp.Plan != (core.Plan{Name: core.PlanUnlimited}) {
		t.Fatalf("default plan %+v", wp)
	}
	uitest.WantError(t, e.As(t, e.Owner, "GET", "/api/v1/w/acme/plan", ""), http.StatusNotFound, "not_found")

	// on the free plan a second member answers quota_exceeded
	planOf(t, e.As(t, e.Owner, "PUT", "/api/v1/admin/w/acme/plan", `{"plan":"free"}`))
	uitest.WantError(t, e.As(t, e.Other, "POST", "/api/v1/w/acme/members", `{"login":"monalisa"}`), http.StatusConflict, "quota_exceeded")
}

// TestAdminDefaultsToOwner: without CARDOUT_ADMINS the server's owner is the admin, and only on
// the board: neither the static bearer nor an agent token reaches the admin API. Each admin
// action is in the workspace's audit log.
func TestAdminDefaultsToOwner(t *testing.T) {
	e := uitest.NewTok(t)
	_, value := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	path := "/api/v1/admin/w/acme/plan"
	body := `{"plan":"free"}`
	uitest.WantError(t, e.Board(t, e.Hubot, "PUT", path, body), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, uitest.SvcToken, "PUT", path, body), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, value, "PUT", path, body), http.StatusConflict, "forbidden")
	noOrigin := e.Do(t, e.H, uitest.SvcClient{Remote: uitest.SvcRemote, Host: uitest.SvcHost, Cookie: e.Owner}, "PUT", path, body)
	uitest.WantError(t, noOrigin, http.StatusConflict, "forbidden")
	// a same-origin GET carries no Origin: the board's session alone reads the admin API
	if rec := e.Do(t, e.H, uitest.SvcClient{Remote: uitest.SvcRemote, Host: uitest.SvcHost, Cookie: e.Owner}, "GET", "/api/v1/admin/audit", ""); rec.Code != http.StatusOK {
		t.Fatalf("same-origin admin GET = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, e.Do(t, e.H, uitest.SvcClient{Remote: uitest.SvcRemote, Host: uitest.SvcHost, Cookie: e.Hubot}, "GET", "/api/v1/admin/audit", ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, uitest.SvcToken, "GET", "/api/v1/admin/audit", ""), http.StatusConflict, "forbidden")
	acme, err := e.St.WorkspaceID(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	assigned := func() []core.AuditEntry {
		t.Helper()
		page, err := e.St.ListAudit(context.Background(), acme, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []core.AuditEntry
		for _, a := range page.Entries {
			if a.Action == core.AuditPlanAssign {
				out = append(out, a)
			}
		}
		return out
	}
	if got := assigned(); len(got) != 0 {
		t.Fatalf("a refused call was audited: %+v", got)
	}

	if wp := planOf(t, e.Board(t, e.Owner, "PUT", path, body)); wp.Plan.Name != core.PlanFree {
		t.Fatalf("assigned %+v", wp)
	}
	if got := assigned(); len(got) != 1 || got[0].Actor.Name != "octocat" || !strings.Contains(string(got[0].Detail), `"to":"free"`) {
		t.Fatalf("audit of the admin action = %+v", got)
	}
	// the agent token reads its workspace's plan
	if wp := planOf(t, e.Bearer(t, value, "GET", "/api/v1/plan", "")); wp.Workspace != "default" {
		t.Fatalf("plan %+v", wp)
	}
}

func TestRateLimitByCredential(t *testing.T) {
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
	h := uitest.NewServer(zerolog.Nop(), st, server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken}),
		server.WithRateLimits(ops.RateLimits{Token: 2}))
	get := func(header map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/v1/workspaces", nil)
		req.RemoteAddr = uitest.SvcRemote
		for k, v := range header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	bearer := map[string]string{"Authorization": "Bearer " + uitest.SvcToken}
	for range 2 {
		if rec := get(bearer); rec.Code != http.StatusOK {
			t.Fatalf("status %d %s", rec.Code, rec.Body)
		}
	}
	rec := get(bearer)
	uitest.WantError(t, rec, http.StatusTooManyRequests, "rate_limited")
	if s, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || s < 1 || s > 30 {
		t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	// no IP limit was set: an unauthenticated request still gets its 401
	if rec := get(nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d", rec.Code)
	}
}

func TestRateLimitByWorkspace(t *testing.T) {
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
	h := uitest.NewServer(zerolog.Nop(), st, server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken}),
		server.WithRateLimits(ops.RateLimits{Workspace: 2}))
	get := func(path string) int {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = uitest.SvcRemote
		req.Header.Set("Authorization", "Bearer "+uitest.SvcToken)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if a, b, c := get("/api/v1/repos"), get("/api/v1/plan"), get("/api/v1/repos"); a != 200 || b != 200 || c != http.StatusTooManyRequests {
		t.Fatalf("statuses %d %d %d", a, b, c)
	}
	// a route outside any workspace does not count
	if code := get("/api/v1/workspaces"); code != http.StatusOK {
		t.Fatalf("workspaces = %d", code)
	}
}

func TestRateLimitByAddress(t *testing.T) {
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
	h := uitest.NewServer(zerolog.Nop(), st, server.WithPublicURL(uitest.SvcPublic),
		server.WithService(auth.ServiceConfig{Token: uitest.SvcToken, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}),
		server.WithRateLimits(ops.RateLimits{IP: 1}))
	get := func(remote, forwarded, path string) int {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = remote
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if a, b := get(uitest.SvcRemote, "", "/robots.txt"), get(uitest.SvcRemote, "", "/robots.txt"); a != 200 || b != http.StatusTooManyRequests {
		t.Fatalf("statuses %d %d", a, b)
	}
	// the probes and the board's files are never limited; sign-in is
	for _, path := range []string{"/healthz", "/", "/app.js", "/css/tokens.css"} {
		if code := get(uitest.SvcRemote, "", path); code != http.StatusOK {
			t.Fatalf("%s = %d", path, code)
		}
	}
	if code := get(uitest.SvcRemote, "", "/auth/github/login"); code != http.StatusTooManyRequests {
		t.Fatalf("sign-in = %d", code)
	}
	// behind a trusted proxy each client has its own bucket, by the address the proxy saw
	if a, b := get(uitest.SvcProxy, "1.2.3.4, 198.51.100.1", "/robots.txt"), get(uitest.SvcProxy, "198.51.100.2", "/robots.txt"); a != 200 || b != 200 {
		t.Fatalf("proxied %d %d", a, b)
	}
	if code := get(uitest.SvcProxy, "9.9.9.9, 198.51.100.1", "/robots.txt"); code != http.StatusTooManyRequests {
		t.Fatalf("forged first hop = %d", code)
	}
	// an untrusted peer's X-Forwarded-For is ignored
	if code := get(uitest.SvcRemote, "198.51.100.3", "/robots.txt"); code != http.StatusTooManyRequests {
		t.Fatalf("untrusted forwarded = %d", code)
	}
}

// TestRateLimitLocal: outside service mode a loopback peer is never limited, another one is.
func TestRateLimitLocal(t *testing.T) {
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
	h := uitest.NewServer(zerolog.Nop(), st, server.WithRateLimits(ops.RateLimits{Token: 1, Workspace: 1, IP: 1}))
	get := func(remote string) int {
		req := httptest.NewRequest("GET", "/api/v1/repos", nil)
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for range 3 {
		if code := get("127.0.0.1:5000"); code != http.StatusOK {
			t.Fatalf("loopback = %d", code)
		}
	}
	if a, b := get(uitest.SvcRemote), get(uitest.SvcRemote); a != http.StatusOK || b != http.StatusTooManyRequests {
		t.Fatalf("remote %d %d", a, b)
	}
}
