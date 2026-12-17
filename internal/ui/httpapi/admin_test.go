package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// adminPath is the admin route of login's user: "" for the detail, or an action on them.
func adminPath(login, action string) string {
	p := "/api/v1/admin/users/" + strconv.FormatInt(uitest.GhID(login), 10)
	if action != "" {
		p += "/" + action
	}
	return p
}

// serverActions returns the actions of the server-wide audit log, newest first, as the owner reads
// it; every row must be the owner's.
func serverActions(t *testing.T, e *uitest.Tok) []string {
	t.Helper()
	rec := e.Board(t, e.Owner, "GET", "/api/v1/admin/audit", "")
	out := []string{}
	for _, row := range auditPageOf(t, rec).Entries {
		if row.Actor != (core.Actor{Kind: "human", Name: "octocat"}) {
			t.Fatalf("row of %+v: %s %s", row.Actor, row.Action, row.Detail)
		}
		out = append(out, row.Action)
	}
	return out
}

// borrowed adds a github.com repository of the default workspace that reads with hubot's sign-in.
func borrowed(t *testing.T, e *uitest.Tok) core.Repo {
	t.Helper()
	r, err := e.St.CreateRepo(t.Context(), core.NewRepo{URL: "https://github.com/o/borrows", TokenLogin: new("hubot")})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestDeactivateUserEndToEnd: deactivating a user over the API ends their session, their agent
// token, their open stream and the sign-in a repository borrows, at once; reactivating gives all
// but the session back, and each change is in the server-wide audit log.
func TestDeactivateUserEndToEnd(t *testing.T) {
	e := uitest.NewTok(t)
	repo := borrowed(t, e)
	_, value := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = e.Wrapped(t, srv.Listener.Addr().String())
	srv.Start()
	t.Cleanup(srv.Close)
	hubots := uitest.StreamAs(t, srv.URL+"/api/v1/events", uitest.SecureCookie(e.Hubot))
	owners := uitest.StreamAs(t, srv.URL+"/api/v1/events", uitest.SecureCookie(e.Owner))

	// repoOf is the borrowing repository as the owner's board reads it
	repoOf := func() core.Repo {
		t.Helper()
		for _, r := range uitest.Decode[[]core.Repo](t, e.Board(t, e.Owner, "GET", "/api/v1/repos", ""), http.StatusOK) {
			if r.Hash == repo.Hash {
				return r
			}
		}
		t.Fatal("the borrowing repository is gone")
		return core.Repo{}
	}
	if r := repoOf(); r.TokenSource != core.TokenFromLogin {
		t.Fatalf("before = %+v", r)
	}

	u := uitest.Decode[core.User](t, e.Board(t, e.Owner, "POST", adminPath("hubot", "deactivate"), ""), http.StatusOK)
	if u.Login != "hubot" || u.DeactivatedAt == nil || core.Deref(u.DeactivatedBy) != "octocat" || u.Sessions != 0 {
		t.Fatalf("deactivated = %+v", u)
	}
	hubots.Ends(t)
	uitest.WantError(t, e.Board(t, e.Hubot, "GET", "/api/v1/repos", ""), http.StatusUnauthorized, "unauthorized")
	uitest.WantError(t, e.Bearer(t, value, "GET", "/api/v1/repos", ""), http.StatusUnauthorized, "unauthorized")
	if r := repoOf(); r.HasToken || !r.LinkDeactivated {
		t.Fatalf("the borrowing repository = %+v, want it without a token", r)
	}
	// anyone else's stream goes on
	uitest.Created[core.Card](t, e.Board(t, e.Owner, "POST", "/api/v1/repos/"+e.R1+"/cards", `{"type":"task","subject":"after"}`))
	for owners.Change(t).Kind != "cards" {
	}

	if u := uitest.Decode[core.User](t, e.Board(t, e.Owner, "POST", adminPath("hubot", "reactivate"), ""), http.StatusOK); u.DeactivatedAt != nil {
		t.Fatalf("reactivated = %+v", u)
	}
	if rec := e.Bearer(t, value, "GET", "/api/v1/repos", ""); rec.Code != http.StatusOK {
		t.Fatalf("agent token once reactivated = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, e.Board(t, e.Hubot, "GET", "/api/v1/repos", ""), http.StatusUnauthorized, "unauthorized")
	if r := repoOf(); r.TokenSource != core.TokenFromLogin || r.LinkDeactivated {
		t.Fatalf("the borrowing repository once reactivated = %+v", r)
	}

	// signing out everywhere ends the sessions alone
	again := uitest.Session(t, e.St, "hubot", "")
	uitest.Session(t, e.St, "hubot", "")
	if out := uitest.Decode[map[string]int](t, e.Board(t, e.Owner, "POST", adminPath("hubot", "signout"), ""), http.StatusOK); out["ended"] != 2 {
		t.Fatalf("signout = %v, want 2 ended", out)
	}
	uitest.WantError(t, e.Board(t, again, "GET", "/api/v1/repos", ""), http.StatusUnauthorized, "unauthorized")
	if rec := e.Bearer(t, value, "GET", "/api/v1/repos", ""); rec.Code != http.StatusOK {
		t.Fatalf("agent token after signing out = %d %s", rec.Code, rec.Body)
	}

	// so is putting a workspace on a plan, beside its row in the workspace's own log
	planOf(t, e.Board(t, e.Owner, "PUT", "/api/v1/admin/w/acme/plan", `{"plan":"free"}`))
	want := []string{core.AuditPlanAssign, core.AuditUserSignOut, core.AuditUserReactivate, core.AuditUserDeactivate}
	if got := serverActions(t, e); !slices.Equal(got, want) {
		t.Fatalf("server-wide audit = %v, want %v", got, want)
	}
}

// TestAdminUsersAPI: the list and the detail say who is protected, and the detail names what
// deactivating the user reaches.
func TestAdminUsersAPI(t *testing.T) {
	e := uitest.NewTok(t)
	repo := borrowed(t, e)
	type user struct {
		core.UserDetail
		Protected bool `json:"protected"`
	}
	type page struct {
		Users []user `json:"users"`
		Total int    `json:"total"`
	}
	get := func(query string) page {
		t.Helper()
		return uitest.Decode[page](t, e.Board(t, e.Owner, "GET", "/api/v1/admin/users"+query, ""), http.StatusOK)
	}
	all := get("")
	if all.Total != 2 || len(all.Users) != 2 || all.Users[0].Login != "hubot" || all.Users[0].Protected ||
		all.Users[1].Login != "octocat" || !all.Users[1].Protected {
		t.Fatalf("users = %+v, want hubot and the protected octocat", all)
	}
	if p := get("?q=OCTO&limit=1"); p.Total != 1 || p.Users[0].Login != "octocat" {
		t.Fatalf("search = %+v", p)
	}
	if p := get("?offset=1&limit=1"); p.Total != 2 || len(p.Users) != 1 || p.Users[0].Login != "octocat" {
		t.Fatalf("second page = %+v", p)
	}
	if p := get("?state=deactivated"); p.Total != 0 || p.Users == nil {
		t.Fatalf("deactivated = %+v, want an empty list", p)
	}

	hubot := uitest.Decode[user](t, e.Board(t, e.Owner, "GET", adminPath("hubot", ""), ""), http.StatusOK)
	if hubot.Protected || !slices.Equal(hubot.Borrowing, []core.BorrowingRepo{{Hash: repo.Hash, Name: repo.Name, Workspace: "default"}}) {
		t.Fatalf("hubot = %+v", hubot)
	}
	if w := hubot.Workspaces; len(w) != 2 || w[0] != (core.UserWorkspace{Slug: "acme", Name: "ACME", Role: core.RoleOwner, SoleOwner: true}) ||
		w[1].Slug != "default" || w[1].Role != core.RoleMember || w[1].SoleOwner {
		t.Fatalf("hubot's workspaces = %+v", w)
	}
	octocat := uitest.Decode[user](t, e.Board(t, e.Owner, "GET", adminPath("octocat", ""), ""), http.StatusOK)
	if !octocat.Protected || octocat.Borrowing == nil || len(octocat.Borrowing) != 0 {
		t.Fatalf("octocat = %+v", octocat)
	}

	for _, action := range []string{"", "deactivate", "reactivate", "signout"} {
		method := "POST"
		if action == "" {
			method = "GET"
		}
		uitest.WantError(t, e.Board(t, e.Owner, method, adminPath("nobody", action), ""), http.StatusNotFound, "not_found")
		for _, id := range []string{"0", "-1", "hubot"} {
			path := strings.TrimSuffix("/api/v1/admin/users/"+id+"/"+action, "/")
			uitest.WantError(t, e.Board(t, e.Owner, method, path, ""), http.StatusBadRequest, "invalid")
		}
	}
}

// TestAdminNotDeactivated: neither the admin who asks nor another one can be deactivated, nor the
// server's owner, nor anyone while the owner has yet to sign in; nothing is logged for a refusal.
func TestAdminNotDeactivated(t *testing.T) {
	e := uitest.NewServiceAuth(t, memberAPI, server.WithAdmins(uitest.Admins(t, memberAPI, "monalisa", "hubot")))
	admin := uitest.Session(t, e.St, "monalisa", "")
	uitest.Session(t, e.St, "hubot", "")
	uitest.Session(t, e.St, "ghost", "")
	send := func(method, path string) *httptest.ResponseRecorder {
		return e.Do(t, uitest.Req{Method: method, Path: path, Origin: uitest.SvcPublic, Cookies: []*http.Cookie{uitest.SecureCookie(admin)}})
	}
	refused := func(login, why string) {
		t.Helper()
		rec := send("POST", adminPath(login, "deactivate"))
		uitest.WantError(t, rec, http.StatusConflict, "conflict")
		if !strings.Contains(rec.Body.String(), why) {
			t.Fatalf("deactivating %s = %s, want %q", login, rec.Body, why)
		}
	}
	refused("ghost", "the owner must sign in once first")
	uitest.Session(t, e.St, "octocat", uitest.SvcOwner)
	refused("monalisa", "admin")
	refused("hubot", "admin")
	refused("octocat", "owner")
	if rec := send("GET", "/api/v1/admin/overview"); rec.Code != http.StatusOK {
		t.Fatalf("the admin's session after the refusals = %d %s", rec.Code, rec.Body)
	}
	if page := auditPageOf(t, send("GET", "/api/v1/admin/audit")); len(page.Entries) != 0 {
		t.Fatalf("audit of refused changes = %+v", page.Entries)
	}
	if rec := send("POST", adminPath("ghost", "deactivate")); rec.Code != http.StatusOK {
		t.Fatalf("deactivating ghost = %d %s", rec.Code, rec.Body)
	}
}

// TestAdminListsAPI: the repositories, workspaces, plans and counts of the whole server, and what
// each list refuses to be asked.
func TestAdminListsAPI(t *testing.T) {
	e := uitest.NewTok(t)
	borrowed(t, e)
	get := func(path string) *httptest.ResponseRecorder {
		return e.Board(t, e.Owner, "GET", "/api/v1/admin/"+path, "")
	}
	type repos struct {
		Repos []core.AdminRepo `json:"repos"`
		Total int              `json:"total"`
	}
	if p := uitest.Decode[repos](t, get("repos?workspace=default&q=BORROWS&status=unknown"), http.StatusOK); p.Total != 1 ||
		p.Repos[0].Workspace != "default" || p.Repos[0].TokenSource != core.TokenFromLogin ||
		p.Repos[0].Review != core.ReviewApproved || p.Repos[0].ReviewRequestedBy != nil || p.Repos[0].ReviewedBy != nil {
		t.Fatalf("repos = %+v", p)
	}
	if p := uitest.Decode[repos](t, get("repos?workspace=acme"), http.StatusOK); p.Total != 0 || p.Repos == nil {
		t.Fatalf("acme's repos = %+v, want an empty list", p)
	}
	ws := uitest.Decode[struct {
		Workspaces []core.AdminWorkspace `json:"workspaces"`
		Total      int                   `json:"total"`
	}](t, get("workspaces?q=acme"), http.StatusOK)
	if ws.Total != 1 || ws.Workspaces[0].Name != "ACME" || ws.Workspaces[0].Plan.Name != core.PlanUnlimited || !slices.Equal(ws.Workspaces[0].Owners, []string{"hubot"}) {
		t.Fatalf("workspaces = %+v", ws)
	}
	plans := uitest.Decode[map[string][]core.AdminPlan](t, get("plans"), http.StatusOK)["plans"]
	if len(plans) != 2 || plans[0].Name != core.PlanFree || !plans[0].Builtin || plans[1].Workspaces != 2 {
		t.Fatalf("plans = %+v", plans)
	}
	if o := uitest.Decode[core.AdminOverview](t, get("overview"), http.StatusOK); o.Users.Total != 2 || o.Repos.Total != 3 || o.Workspaces.Total != 2 || o.Cards != 2 || o.Sessions != 2 {
		t.Fatalf("overview = %+v", o)
	}

	for _, path := range []string{
		"users?limit=0", "users?limit=201", "users?limit=x", "users?offset=-1", "users?offset=x", "users?state=gone", "users?q=%00", "users?q=%ff",
		"users?q=" + strings.Repeat("x", core.MaxAdminSearch+1), "repos?status=bad", "repos?review=open", "repos?workspace=A%20B", "repos?limit=0", "workspaces?offset=-1",
	} {
		uitest.WantError(t, get(path), http.StatusBadRequest, "invalid")
	}
}

// TestAdminAnswersHoldNoSecret: no admin answer holds a token or its hash, a card, an owner's
// email address, a session or a repository's rules.
func TestAdminAnswersHoldNoSecret(t *testing.T) {
	e := uitest.NewTok(t)
	borrowed(t, e)
	_, value := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	if _, err := e.St.CreateRepo(t.Context(), core.NewRepo{URL: "https://github.com/o/own", Token: new("ghp_own")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.St.SyncRules(t.Context(), e.R1, []byte("version: 1\nverify:\n  - the rules text\n"), core.SourceAgent, core.Actor{Kind: "agent", Name: "claude"}); err != nil {
		t.Fatal(err)
	}
	secrets := []string{"gho_", "ghp_", core.AgentTokenPrefix, value, e.Hubot.Value, e.Owner.Value, e.K1, "work " + e.R1, "owner@example.com", "the rules text"}
	for _, r := range [][2]string{
		{"GET", "/api/v1/admin/overview"}, {"GET", "/api/v1/admin/users"}, {"GET", adminPath("hubot", "")}, {"GET", adminPath("octocat", "")},
		{"GET", "/api/v1/admin/repos"}, {"GET", "/api/v1/admin/workspaces"}, {"GET", "/api/v1/admin/plans"},
		{"POST", adminPath("hubot", "deactivate")}, {"POST", adminPath("hubot", "reactivate")}, {"POST", adminPath("hubot", "signout")},
		{"GET", "/api/v1/admin/audit"},
	} {
		rec := e.Board(t, e.Owner, r[0], r[1], "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d %s", r[0], r[1], rec.Code, rec.Body)
		}
		for _, s := range secrets {
			if strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(s)) {
				t.Errorf("%s %s holds %q: %s", r[0], r[1], s, rec.Body)
			}
		}
	}
}

// adminRoutes are the routes that exist in service mode alone.
var adminRoutes = [][2]string{
	{"GET", "/api/v1/admin/overview"}, {"GET", "/api/v1/admin/users"}, {"GET", adminPath("hubot", "")},
	{"POST", adminPath("hubot", "deactivate")}, {"POST", adminPath("hubot", "reactivate")}, {"POST", adminPath("hubot", "signout")},
	{"GET", "/api/v1/admin/repos"}, {"GET", "/api/v1/admin/workspaces"}, {"GET", "/api/v1/admin/plans"},
	{"GET", "/api/v1/admin/alerts"}, {"POST", "/api/v1/admin/alerts/test"},
	{"POST", "/api/v1/admin/repos/0000000A/approve"}, {"POST", "/api/v1/admin/repos/0000000A/reject"},
}

// TestAdminRoutesNeedAdminSession: a member, the static bearer, an agent token of the owner's and
// a write without an Origin are refused on every route, before it looks at what was asked.
func TestAdminRoutesNeedAdminSession(t *testing.T) {
	e := uitest.NewTok(t)
	_, value := e.Mint(t, e.Owner, "/api/v1/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	for _, r := range adminRoutes {
		rec := e.Board(t, e.Hubot, r[0], r[1], "")
		uitest.WantError(t, rec, http.StatusConflict, "forbidden")
		if strings.Contains(rec.Body.String(), "plan") {
			t.Errorf("%s %s is refused over plans: %s", r[0], r[1], rec.Body)
		}
		uitest.WantError(t, e.Board(t, e.Hubot, r[0], r[1]+"?limit=0", ""), http.StatusConflict, "forbidden")
		for _, token := range []string{uitest.SvcToken, value} {
			uitest.WantError(t, e.Bearer(t, token, r[0], r[1], ""), http.StatusConflict, "forbidden")
		}
		if r[0] == "POST" {
			noOrigin := uitest.SvcClient{Remote: uitest.SvcRemote, Host: uitest.SvcHost, Cookie: e.Owner}
			uitest.WantError(t, e.Do(t, e.H, noOrigin, r[0], r[1], ""), http.StatusConflict, "forbidden")
		}
	}
	if u, err := e.St.AdminUser(t.Context(), uitest.GhID("hubot")); err != nil || u.DeactivatedAt != nil || u.Sessions != 1 {
		t.Fatalf("hubot after the refusals = %+v, %v", u, err)
	}
}

// TestAdminRoutesServiceOnly: outside service mode, where everyone signed in counts as the owner,
// the routes are not there, and the older plan routes refuse anyone CARDOUT_ADMINS does not list.
func TestAdminRoutesServiceOnly(t *testing.T) {
	e := uitest.NewWS(t)
	for _, r := range adminRoutes {
		uitest.WantError(t, e.As(t, e.Owner, r[0], r[1], ""), http.StatusNotFound, "not_found")
	}
	uitest.WantError(t, e.As(t, e.Owner, "PUT", "/api/v1/admin/plans/pro", `{"maxRepos":5}`), http.StatusConflict, "forbidden")
}
