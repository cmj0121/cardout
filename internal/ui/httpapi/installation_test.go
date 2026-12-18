package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/ui/httpapi"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// installAPI is uitest.Octocat's GitHub: its sign-in reaches the installations in installs, and it is
// an active admin of the organizations in admins; orgErr fails every membership read.
type installAPI struct {
	uitest.GitHub
	installs []gitsrc.UserInstallation
	admins   map[string]bool
	orgErr   error
}

func (f *installAPI) OrgAdmin(_ context.Context, token, org string) (bool, error) {
	if token != apptest.AccessToken {
		return false, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	if f.orgErr != nil {
		return false, f.orgErr
	}
	return f.admins[org], nil
}

func (f *installAPI) UserInstallations(_ context.Context, token string) ([]gitsrc.UserInstallation, error) {
	if token != apptest.AccessToken {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	return f.installs, nil
}

type installEnv struct {
	*uitest.Auth
	api    *installAPI
	app    *apptest.App
	rd     *apptest.InstallReader
	cookie *http.Cookie
}

func newInstallEnv(t *testing.T) *installEnv {
	t.Helper()
	loop, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	api := &installAPI{GitHub: uitest.GitHub{Account: uitest.Octocat}, admins: map[string]bool{"octo": true},
		installs: []gitsrc.UserInstallation{{ID: 7, Account: "octo", AccountID: 9919, AccountType: "Organization"}}}
	app := &apptest.App{}
	rd := &apptest.InstallReader{Reader: apptest.NewReader(), Private: map[string]bool{"https://github.com/octo/private": true}}
	e := uitest.NewAuth(t, api, server.WithReader(rd), server.WithGitHubApp(app, "whsec_test"), server.WithMergeCheck(loop, &wg))
	t.Cleanup(func() { stop(); wg.Wait() })
	return &installEnv{Auth: e, api: api, app: app, rd: rd, cookie: e.SignIn(t)}
}

func (e *installEnv) post(t *testing.T, path, body string, cookies ...*http.Cookie) *installRec {
	t.Helper()
	if cookies == nil {
		cookies = []*http.Cookie{e.cookie}
	}
	rec := e.Do(t, uitest.Req{Method: "POST", Path: path, Origin: uitest.Canonical, Body: body, Cookies: cookies})
	e.noSecret(t, rec.Body.String())
	return &installRec{code: rec.Code, body: rec.Body.String()}
}

type installRec struct {
	code int
	body string
}

// noSecret fails when a GitHub token shows in body or the log.
func (e *installEnv) noSecret(t *testing.T, body string) {
	t.Helper()
	for _, secret := range []string{apptest.AccessToken, apptest.InstToken} {
		if strings.Contains(body, secret) || strings.Contains(e.Logs.String(), secret) {
			t.Fatalf("a token leaked into a response or the log: %s", body)
		}
	}
}

// start begins an install in the workspace of prefix ("/api/v1" or "/api/v1/w/<slug>") and
// returns its state.
func (e *installEnv) start(t *testing.T, prefix string, cookies ...*http.Cookie) string {
	t.Helper()
	rec := e.post(t, prefix+"/installation/start", "", cookies...)
	var out struct{ URL string }
	if rec.code != http.StatusOK || json.Unmarshal([]byte(rec.body), &out) != nil {
		t.Fatalf("start = %d %s", rec.code, rec.body)
	}
	u, err := url.Parse(out.URL)
	if err != nil || u.Host != "github.com" || u.Path != "/apps/cardout-test/installations/new" || len(u.Query().Get("state")) != 64 {
		t.Fatalf("install URL = %s", out.URL)
	}
	return u.Query().Get("state")
}

func (e *installEnv) link(t *testing.T, prefix string, id int64, state string, cookies ...*http.Cookie) *installRec {
	t.Helper()
	return e.post(t, prefix+"/installation", `{"installationId":`+strconv.FormatInt(id, 10)+`,"state":"`+state+`"}`, cookies...)
}

func wantInstallCode(t *testing.T, rec *installRec, status int, code string) {
	t.Helper()
	var body struct{ Error struct{ Code string } }
	_ = json.Unmarshal([]byte(rec.body), &body)
	if rec.code != status || body.Error.Code != code {
		t.Fatalf("= %d %s, want %d %s", rec.code, rec.body, status, code)
	}
}

func (e *installEnv) installation(t *testing.T, ws int64) (core.Installation, bool) {
	t.Helper()
	in, err := e.St.WorkspaceInstallation(context.Background(), ws)
	if core.CodeOf(err) == core.NotFound {
		return in, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return in, true
}

func TestInstallationLink(t *testing.T) {
	e := newInstallEnv(t)

	state := e.start(t, "/api/v1")
	rec := e.Do(t, uitest.Req{Path: httpapi.AppSetupPath + "?installation_id=7&setup_action=install&state=" + state})
	if want := "/#/repo/settings/members?installation_id=7&state=" + state; rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
		t.Fatalf("setup = %d %s", rec.Code, rec.Header().Get("Location"))
	}

	// an installation uitest.Octocat's own sign-in does not reach: forbidden, nothing written
	wantInstallCode(t, e.link(t, "/api/v1", 99, state), http.StatusConflict, "forbidden")
	if in, ok := e.installation(t, core.DefaultWorkspace); ok {
		t.Fatalf("a refused link wrote %+v", in)
	}
	// the state was used up
	wantInstallCode(t, e.link(t, "/api/v1", 7, state), http.StatusConflict, "forbidden")

	// a state of another session, or another workspace, links nothing
	other := e.SignIn(t)
	wantInstallCode(t, e.link(t, "/api/v1", 7, e.start(t, "/api/v1", other)), http.StatusConflict, "forbidden")
	wantInstallCode(t, e.link(t, "/api/v1", 7, "deadbeef"), http.StatusConflict, "forbidden")

	rec2 := e.link(t, "/api/v1", 7, e.start(t, "/api/v1"))
	var in core.Installation
	if rec2.code != http.StatusOK || json.Unmarshal([]byte(rec2.body), &in) != nil || in.ID != 7 || in.Account != "octo" {
		t.Fatalf("link = %d %s", rec2.code, rec2.body)
	}
	got := e.Do(t, uitest.Req{Path: "/api/v1/installation", Cookies: []*http.Cookie{e.cookie}})
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"configured":true`) || !strings.Contains(got.Body.String(), `"installationId":7`) {
		t.Fatalf("status = %d %s", got.Code, got.Body.String())
	}

	// the same installation, linked again from another workspace uitest.Octocat owns: conflict
	apptest.ExecAt(t, e.DBPath, "INSERT INTO workspaces (slug, name, created_at) VALUES ('acme', 'Acme', 't')")
	apptest.ExecAt(t, e.DBPath, "INSERT INTO members (workspace_id, user_id, login, role) SELECT id, 583231, 'uitest.Octocat', 'owner' FROM workspaces WHERE slug = 'acme'")
	state = e.start(t, "/api/v1/w/acme")
	rec = e.Do(t, uitest.Req{Path: httpapi.AppSetupPath + "?installation_id=7&setup_action=install&state=" + state})
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/#/w/acme/repo/settings/members?") {
		t.Fatalf("setup of acme = %s", loc)
	}
	wantInstallCode(t, e.link(t, "/api/v1/w/acme", 7, state), http.StatusConflict, "conflict")
	// a default-workspace state does not link acme
	wantInstallCode(t, e.link(t, "/api/v1/w/acme", 7, e.start(t, "/api/v1")), http.StatusConflict, "forbidden")
	e.noSecret(t, "")
}

// TestInstallationLinkNeedsGitHubAdmin: an organization member who reaches only some of the
// repositories an organization's installation covers cannot link it, so their workspace never
// reads the others with its token; an admin of the organization, or the user an installation
// is on, still links it.
func TestInstallationLinkNeedsGitHubAdmin(t *testing.T) {
	e := newInstallEnv(t)
	e.api.installs = append(e.api.installs,
		gitsrc.UserInstallation{ID: 8, Account: "octocat", AccountID: uitest.Octocat.ID, AccountType: "User"},
		gitsrc.UserInstallation{ID: 9, Account: "hubot", AccountID: 1, AccountType: "User"},
		gitsrc.UserInstallation{ID: 10, Account: "bigcorp", AccountID: 2, AccountType: "Enterprise"},
	)

	// uitest.Octocat is a plain member of octo: GET /user/installations lists installation 7 all the
	// same, since uitest.Octocat reaches one of its repositories
	e.api.admins["octo"] = false
	wantInstallCode(t, e.link(t, "/api/v1", 7, e.start(t, "/api/v1")), http.StatusConflict, "forbidden")
	if in, ok := e.installation(t, core.DefaultWorkspace); ok {
		t.Fatalf("a member linked the organization's installation: %+v", in)
	}
	// GitHub refuses the membership read: nothing links either
	e.api.admins["octo"] = true
	e.api.orgErr = &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	wantInstallCode(t, e.link(t, "/api/v1", 7, e.start(t, "/api/v1")), http.StatusConflict, "forbidden")
	e.api.orgErr = &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	if rec := e.link(t, "/api/v1", 7, e.start(t, "/api/v1")); rec.code == http.StatusOK {
		t.Fatalf("an unreadable membership linked: %s", rec.body)
	}
	e.api.orgErr = nil
	// another user's installation, and an enterprise's, link nothing
	wantInstallCode(t, e.link(t, "/api/v1", 9, e.start(t, "/api/v1")), http.StatusConflict, "forbidden")
	wantInstallCode(t, e.link(t, "/api/v1", 10, e.start(t, "/api/v1")), http.StatusConflict, "forbidden")
	if in, ok := e.installation(t, core.DefaultWorkspace); ok {
		t.Fatalf("a refused link wrote %+v", in)
	}

	// uitest.Octocat's own installation links
	if rec := e.link(t, "/api/v1", 8, e.start(t, "/api/v1")); rec.code != http.StatusOK {
		t.Fatalf("own installation = %d %s", rec.code, rec.body)
	}
	// and, as an admin of octo, so does the organization's
	if rec := e.link(t, "/api/v1", 7, e.start(t, "/api/v1")); rec.code != http.StatusOK {
		t.Fatalf("admin = %d %s", rec.code, rec.body)
	}
	if in, ok := e.installation(t, core.DefaultWorkspace); !ok || in.ID != 7 {
		t.Fatalf("linked = %+v, %v", in, ok)
	}
	e.noSecret(t, "")
}

func TestInstallationLinkNeedsAManagerOnTheBoard(t *testing.T) {
	e := newInstallEnv(t)
	// without a session, or from a script without an Origin
	wantInstallCode(t, e.post(t, "/api/v1/installation/start", "", &http.Cookie{Name: auth.SessionCookie, Value: "nope"}), http.StatusUnauthorized, "unauthorized")
	rec := e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/installation/start"})
	wantInstallCode(t, &installRec{rec.Code, rec.Body.String()}, http.StatusConflict, "forbidden")

	apptest.ExecAt(t, e.DBPath, "INSERT INTO workspaces (slug, name, created_at) VALUES ('acme', 'Acme', 't')")
	apptest.ExecAt(t, e.DBPath, "INSERT INTO members (workspace_id, user_id, login, role) SELECT id, 583231, 'uitest.Octocat', 'member' FROM workspaces WHERE slug = 'acme'")
	wantInstallCode(t, e.post(t, "/api/v1/w/acme/installation/start", ""), http.StatusConflict, "forbidden")
	rec = e.Do(t, uitest.Req{Path: "/api/v1/w/acme/installation", Cookies: []*http.Cookie{e.cookie}})
	wantInstallCode(t, &installRec{rec.Code, rec.Body.String()}, http.StatusConflict, "forbidden")
	wantInstallCode(t, e.post(t, "/api/v1/w/nope/installation/start", ""), http.StatusNotFound, "not_found")

	// an unknown or expired state goes back to the board with an error
	rec = e.Do(t, uitest.Req{Path: httpapi.AppSetupPath + "?installation_id=7&state=nope"})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/#/repo/settings/members?appError=state" {
		t.Fatalf("setup with a bad state = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	state := e.start(t, "/api/v1")
	rec = e.Do(t, uitest.Req{Path: httpapi.AppSetupPath + "?setup_action=request&state=" + state})
	if rec.Header().Get("Location") != "/#/repo/settings/members?appError=requested" {
		t.Fatalf("setup of a requested install = %s", rec.Header().Get("Location"))
	}
}

func TestInstallationNotConfigured(t *testing.T) {
	e := uitest.NewAuth(t, &installAPI{GitHub: uitest.GitHub{Account: uitest.Octocat}})
	cookie := e.SignIn(t)
	rec := e.Do(t, uitest.Req{Path: "/api/v1/installation", Origin: uitest.Canonical, Cookies: []*http.Cookie{cookie}})
	if rec.Code != http.StatusOK || rec.Body.String() != `{"configured":false,"installation":null}` {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/api/v1/installation/start", "/api/v1/installation"} {
		rec := e.Do(t, uitest.Req{Method: "POST", Path: path, Origin: uitest.Canonical, Body: `{"installationId":7,"state":"x"}`, Cookies: []*http.Cookie{cookie}})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if rec := e.Do(t, uitest.Req{Path: httpapi.AppSetupPath + "?installation_id=7&state=x"}); rec.Code != http.StatusNotFound {
		t.Fatalf("setup = %d", rec.Code)
	}
}

// TestInstallationReadsPrivateRepo: a private repository the linked installation covers reads
// its rules and commits with the installation token, without a token of its own.
func TestInstallationReadsPrivateRepo(t *testing.T) {
	e := newInstallEnv(t)
	ctx := context.Background()
	const priv = "https://github.com/octo/private"
	e.rd.SetFile(priv, "version: 1\nverify:\n  - make test\n")
	e.rd.Push(priv, gitsrc.Commit{SHA: apptest.SHA(1), At: time.Now()})
	repo, err := e.St.CreateRepo(ctx, core.NewRepo{URL: priv})
	if err != nil {
		t.Fatal(err)
	}
	refresh := func() core.Repo {
		t.Helper()
		rec := e.post(t, "/api/v1/repos/"+repo.Hash+"/refresh", "")
		var r core.Repo
		if rec.code != http.StatusOK || json.Unmarshal([]byte(rec.body), &r) != nil {
			t.Fatalf("refresh = %d %s", rec.code, rec.body)
		}
		return r
	}
	if r := refresh(); r.ReadStatus != core.ReadUnreadable {
		t.Fatalf("before the link = %s", r.ReadStatus)
	}
	if rec := e.link(t, "/api/v1", 7, e.start(t, "/api/v1")); rec.code != http.StatusOK {
		t.Fatalf("link = %d %s", rec.code, rec.body)
	}
	r := refresh()
	if r.ReadStatus != core.ReadOK || r.HasToken {
		t.Fatalf("after the link = %s, hasToken %v", r.ReadStatus, r.HasToken)
	}
	rules, err := e.St.GetRules(ctx, repo.Hash)
	if err != nil || len(rules.Verify) != 1 || rules.Verify[0] != "make test" {
		t.Fatalf("rules = %+v, %v", rules, err)
	}
	e.rd.Mu.Lock()
	last := e.rd.Tokens[len(e.rd.Tokens)-1]
	e.rd.Mu.Unlock()
	if last != apptest.InstToken {
		t.Fatal("the commits were not read with the installation token")
	}
	refresh()
	e.app.Mu.Lock()
	minted := e.app.Mints
	e.app.Mu.Unlock()
	if minted != 1 {
		t.Fatalf("installation tokens minted = %d, want 1 kept in memory", minted)
	}

	// a repository the installation does not cover keeps reading anonymously
	pub, err := e.St.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/public"})
	if err != nil {
		t.Fatal(err)
	}
	rec := e.post(t, "/api/v1/repos/"+pub.Hash+"/refresh", "")
	e.rd.Mu.Lock()
	last = e.rd.Tokens[len(e.rd.Tokens)-1]
	e.rd.Mu.Unlock()
	if rec.code != http.StatusOK || last != "" {
		t.Fatalf("uncovered repo = %d, token %q", rec.code, last)
	}
	e.noSecret(t, "")
}

// TestInstallationReportsClientID: the board's status names a sign-in on another client ID,
// with both prefixes, so it can show how to fix it.
func TestInstallationReportsClientID(t *testing.T) {
	e := newInstallEnv(t)
	e.app.AppClientID = "Iv23liAPPCLIENT"
	rec := e.Do(t, uitest.Req{Path: "/api/v1/installation", Cookies: []*http.Cookie{e.cookie}})
	var got map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil ||
		got["clientId"] != repocreds.StateMismatch || got["appClientId"] != "Iv23liAP…" || got["signInClientId"] != "Iv1.test…" {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(e.Logs.String(), `"level":"error"`) {
		t.Fatalf("no error logged: %s", e.Logs)
	}

	ok := newInstallEnv(t)
	rec = ok.Do(t, uitest.Req{Path: "/api/v1/installation", Cookies: []*http.Cookie{ok.cookie}})
	if !strings.Contains(rec.Body.String(), `"clientId":"match"`) || strings.Contains(rec.Body.String(), "appClientId") {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
}

// TestInstallationStartPerPerson: a person who starts install after install, in any session,
// keeps installsPerUser of them and no more.
func TestInstallationStartPerPerson(t *testing.T) {
	e := newInstallEnv(t)
	states := []string{e.start(t, "/api/v1")}
	for range httpapi.InstallsPerUser + 2 {
		states = append(states, e.start(t, "/api/v1", e.SignIn(t)))
	}
	live := 0
	for _, state := range states {
		loc := e.Do(t, uitest.Req{Path: httpapi.AppSetupPath + "?installation_id=7&setup_action=install&state=" + state}).Header().Get("Location")
		if strings.Contains(loc, "state="+state) {
			live++
		}
	}
	if live != httpapi.InstallsPerUser {
		t.Fatalf("live installs of one person = %d, want %d", live, httpapi.InstallsPerUser)
	}
	if loc := e.Do(t, uitest.Req{Path: httpapi.AppSetupPath + "?installation_id=7&state=" + states[len(states)-1]}).Header().Get("Location"); strings.Contains(loc, "appError") {
		t.Fatalf("setup of the newest install = %s", loc)
	}
}
