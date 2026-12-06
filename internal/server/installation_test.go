package server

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

	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

const instToken = "ghs_installationSECRET42"

// installAPI is octocat's GitHub: its sign-in reaches the installations in installs, and it is
// an active admin of the organizations in admins; orgErr fails every membership read.
type installAPI struct {
	fakeGitHubAPI
	installs []gitsrc.UserInstallation
	admins   map[string]bool
	orgErr   error
}

func (f *installAPI) OrgAdmin(_ context.Context, token, org string) (bool, error) {
	if token != testAccessToken {
		return false, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	if f.orgErr != nil {
		return false, f.orgErr
	}
	return f.admins[org], nil
}

func (f *installAPI) UserInstallations(_ context.Context, token string) ([]gitsrc.UserInstallation, error) {
	if token != testAccessToken {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	return f.installs, nil
}

// fakeApp is a GitHub App whose installation 7 covers octo/private and octo/issues. Its pull
// requests have head sha(9) and files, unless err fails every pull request call; it records
// every status it is asked to set.
type fakeApp struct {
	mu        sync.Mutex
	tokens    int
	files     []gitsrc.PullFile
	changed   int   // ChangedFiles; len(files) when 0
	err       error // returned by every pull request call
	statuses  []setStatus
	clientID  string // the App's client ID; testClientID when empty
	clientErr error  // returned by ClientID
	clientAsk int    // ClientID calls
}

// setStatus is one SetCommitStatus call a fakeApp saw.
type setStatus struct {
	token, repo, sha string
	gitsrc.CommitStatus
}

func (f *fakeApp) PullRequest(_ context.Context, token, fullName string, number int) (gitsrc.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return gitsrc.PullRequest{}, f.err
	}
	if token != instToken || number <= 0 {
		return gitsrc.PullRequest{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	n := f.changed
	if n == 0 {
		n = len(f.files)
	}
	return gitsrc.PullRequest{HeadSHA: sha(9), ChangedFiles: n}, nil
}

func (f *fakeApp) PullFiles(_ context.Context, token, fullName string, number int) ([]gitsrc.PullFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if token != instToken {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	if len(f.files) > gitsrc.MaxPullFiles {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonTooLarge}
	}
	return f.files, nil
}

func (f *fakeApp) SetCommitStatus(_ context.Context, token, fullName, sha string, st gitsrc.CommitStatus) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.statuses = append(f.statuses, setStatus{token: token, repo: fullName, sha: sha, CommitStatus: st})
	return nil
}

func (*fakeApp) Slug(context.Context) (string, error) { return "cardout-test", nil }

func (f *fakeApp) ClientID(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clientAsk++
	if f.clientErr != nil {
		return "", f.clientErr
	}
	if f.clientID == "" {
		return testClientID, nil
	}
	return f.clientID, nil
}

func (f *fakeApp) InstallationToken(_ context.Context, id int64) (gitsrc.InstallationToken, error) {
	if id != 7 {
		return gitsrc.InstallationToken{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	f.mu.Lock()
	f.tokens++
	f.mu.Unlock()
	return gitsrc.InstallationToken{Token: instToken, ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (*fakeApp) InstallationRepos(_ context.Context, token string) ([]string, error) {
	if token != instToken {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	return []string{"Octo/Private", "octo/issues"}, nil
}

// installReader serves the repositories in private only to reads carrying instToken.
type installReader struct {
	*fakeReader
	private map[string]bool
	mu      sync.Mutex
	tokens  []string // the token of every Commits and ReadFile call
}

func (p *installReader) check(src gitsrc.Source) error {
	p.mu.Lock()
	p.tokens = append(p.tokens, src.Token)
	p.mu.Unlock()
	if p.private[src.URL] && src.Token != instToken {
		return &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	return nil
}

func (p *installReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	if err := p.check(src); err != nil {
		return "", err
	}
	return p.fakeReader.Probe(ctx, src)
}

func (p *installReader) ReadFile(ctx context.Context, src gitsrc.Source, branch, path string) ([]byte, error) {
	if err := p.check(src); err != nil {
		return nil, err
	}
	return p.fakeReader.ReadFile(ctx, src, branch, path)
}

func (p *installReader) Commits(ctx context.Context, src gitsrc.Source, branch, key string, since time.Time, cur gitsrc.Cursor) ([]gitsrc.Commit, gitsrc.Cursor, error) {
	if err := p.check(src); err != nil {
		return nil, cur, err
	}
	return p.fakeReader.Commits(ctx, src, branch, key, since, cur)
}

type installEnv struct {
	*authEnv
	api    *installAPI
	app    *fakeApp
	rd     *installReader
	cookie *http.Cookie
}

func newInstallEnv(t *testing.T) *installEnv {
	t.Helper()
	loop, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	api := &installAPI{fakeGitHubAPI: fakeGitHubAPI{user: octocat}, admins: map[string]bool{"octo": true},
		installs: []gitsrc.UserInstallation{{ID: 7, Account: "octo", AccountID: 9919, AccountType: "Organization"}}}
	app := &fakeApp{}
	rd := &installReader{fakeReader: newFakeReader(), private: map[string]bool{"https://github.com/octo/private": true}}
	e := newAuthEnv(t, api, WithReader(rd), WithGitHubApp(app, "whsec_test"), WithMergeCheck(loop, &wg))
	t.Cleanup(func() { stop(); wg.Wait() })
	return &installEnv{authEnv: e, api: api, app: app, rd: rd, cookie: e.signIn(t)}
}

func (e *installEnv) post(t *testing.T, path, body string, cookies ...*http.Cookie) *installRec {
	t.Helper()
	if cookies == nil {
		cookies = []*http.Cookie{e.cookie}
	}
	rec := e.do(t, req{method: "POST", path: path, origin: canonical, body: body, cookies: cookies})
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
	for _, secret := range []string{testAccessToken, instToken} {
		if strings.Contains(body, secret) || strings.Contains(e.logs.String(), secret) {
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

func (e *installEnv) installation(t *testing.T, ws int64) (store.Installation, bool) {
	t.Helper()
	in, err := e.st.WorkspaceInstallation(context.Background(), ws)
	if store.CodeOf(err) == store.NotFound {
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
	rec := e.do(t, req{path: appSetupPath + "?installation_id=7&setup_action=install&state=" + state})
	if want := "/#/repo/settings/members?installation_id=7&state=" + state; rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
		t.Fatalf("setup = %d %s", rec.Code, rec.Header().Get("Location"))
	}

	// an installation octocat's own sign-in does not reach: forbidden, nothing written
	wantInstallCode(t, e.link(t, "/api/v1", 99, state), http.StatusConflict, "forbidden")
	if in, ok := e.installation(t, store.DefaultWorkspace); ok {
		t.Fatalf("a refused link wrote %+v", in)
	}
	// the state was used up
	wantInstallCode(t, e.link(t, "/api/v1", 7, state), http.StatusConflict, "forbidden")

	// a state of another session, or another workspace, links nothing
	other := e.signIn(t)
	wantInstallCode(t, e.link(t, "/api/v1", 7, e.start(t, "/api/v1", other)), http.StatusConflict, "forbidden")
	wantInstallCode(t, e.link(t, "/api/v1", 7, "deadbeef"), http.StatusConflict, "forbidden")

	rec2 := e.link(t, "/api/v1", 7, e.start(t, "/api/v1"))
	var in store.Installation
	if rec2.code != http.StatusOK || json.Unmarshal([]byte(rec2.body), &in) != nil || in.ID != 7 || in.Account != "octo" {
		t.Fatalf("link = %d %s", rec2.code, rec2.body)
	}
	got := e.do(t, req{path: "/api/v1/installation", cookies: []*http.Cookie{e.cookie}})
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"configured":true`) || !strings.Contains(got.Body.String(), `"installationId":7`) {
		t.Fatalf("status = %d %s", got.Code, got.Body.String())
	}

	// the same installation, linked again from another workspace octocat owns: conflict
	execAt(t, e.dbPath, "INSERT INTO workspaces (slug, name, created_at) VALUES ('acme', 'Acme', 't')")
	execAt(t, e.dbPath, "INSERT INTO members (workspace_id, user_id, login, role) SELECT id, 583231, 'octocat', 'owner' FROM workspaces WHERE slug = 'acme'")
	state = e.start(t, "/api/v1/w/acme")
	rec = e.do(t, req{path: appSetupPath + "?installation_id=7&setup_action=install&state=" + state})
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
		gitsrc.UserInstallation{ID: 8, Account: "octocat", AccountID: octocat.ID, AccountType: "User"},
		gitsrc.UserInstallation{ID: 9, Account: "hubot", AccountID: 1, AccountType: "User"},
		gitsrc.UserInstallation{ID: 10, Account: "bigcorp", AccountID: 2, AccountType: "Enterprise"},
	)

	// octocat is a plain member of octo: GET /user/installations lists installation 7 all the
	// same, since octocat reaches one of its repositories
	e.api.admins["octo"] = false
	wantInstallCode(t, e.link(t, "/api/v1", 7, e.start(t, "/api/v1")), http.StatusConflict, "forbidden")
	if in, ok := e.installation(t, store.DefaultWorkspace); ok {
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
	if in, ok := e.installation(t, store.DefaultWorkspace); ok {
		t.Fatalf("a refused link wrote %+v", in)
	}

	// octocat's own installation links
	if rec := e.link(t, "/api/v1", 8, e.start(t, "/api/v1")); rec.code != http.StatusOK {
		t.Fatalf("own installation = %d %s", rec.code, rec.body)
	}
	// and, as an admin of octo, so does the organization's
	if rec := e.link(t, "/api/v1", 7, e.start(t, "/api/v1")); rec.code != http.StatusOK {
		t.Fatalf("admin = %d %s", rec.code, rec.body)
	}
	if in, ok := e.installation(t, store.DefaultWorkspace); !ok || in.ID != 7 {
		t.Fatalf("linked = %+v, %v", in, ok)
	}
	e.noSecret(t, "")
}

func TestInstallationLinkNeedsAManagerOnTheBoard(t *testing.T) {
	e := newInstallEnv(t)
	// without a session, or from a script without an Origin
	wantInstallCode(t, e.post(t, "/api/v1/installation/start", "", &http.Cookie{Name: sessionCookie, Value: "nope"}), http.StatusUnauthorized, "unauthorized")
	rec := e.do(t, req{method: "POST", path: "/api/v1/installation/start"})
	wantInstallCode(t, &installRec{rec.Code, rec.Body.String()}, http.StatusConflict, "forbidden")

	execAt(t, e.dbPath, "INSERT INTO workspaces (slug, name, created_at) VALUES ('acme', 'Acme', 't')")
	execAt(t, e.dbPath, "INSERT INTO members (workspace_id, user_id, login, role) SELECT id, 583231, 'octocat', 'member' FROM workspaces WHERE slug = 'acme'")
	wantInstallCode(t, e.post(t, "/api/v1/w/acme/installation/start", ""), http.StatusConflict, "forbidden")
	rec = e.do(t, req{path: "/api/v1/w/acme/installation", cookies: []*http.Cookie{e.cookie}})
	wantInstallCode(t, &installRec{rec.Code, rec.Body.String()}, http.StatusConflict, "forbidden")
	wantInstallCode(t, e.post(t, "/api/v1/w/nope/installation/start", ""), http.StatusNotFound, "not_found")

	// an unknown or expired state goes back to the board with an error
	rec = e.do(t, req{path: appSetupPath + "?installation_id=7&state=nope"})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/#/repo/settings/members?appError=state" {
		t.Fatalf("setup with a bad state = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	state := e.start(t, "/api/v1")
	rec = e.do(t, req{path: appSetupPath + "?setup_action=request&state=" + state})
	if rec.Header().Get("Location") != "/#/repo/settings/members?appError=requested" {
		t.Fatalf("setup of a requested install = %s", rec.Header().Get("Location"))
	}
}

func TestInstallationNotConfigured(t *testing.T) {
	e := newAuthEnv(t, &installAPI{fakeGitHubAPI: fakeGitHubAPI{user: octocat}})
	cookie := e.signIn(t)
	rec := e.do(t, req{path: "/api/v1/installation", origin: canonical, cookies: []*http.Cookie{cookie}})
	if rec.Code != http.StatusOK || rec.Body.String() != `{"configured":false,"installation":null}` {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/api/v1/installation/start", "/api/v1/installation"} {
		rec := e.do(t, req{method: "POST", path: path, origin: canonical, body: `{"installationId":7,"state":"x"}`, cookies: []*http.Cookie{cookie}})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if rec := e.do(t, req{path: appSetupPath + "?installation_id=7&state=x"}); rec.Code != http.StatusNotFound {
		t.Fatalf("setup = %d", rec.Code)
	}
}

// TestInstallationReadsPrivateRepo: a private repository the linked installation covers reads
// its rules and commits with the installation token, without a token of its own.
func TestInstallationReadsPrivateRepo(t *testing.T) {
	e := newInstallEnv(t)
	ctx := context.Background()
	const priv = "https://github.com/octo/private"
	e.rd.setFile(priv, "version: 1\nverify:\n  - make test\n")
	e.rd.push(priv, gitsrc.Commit{SHA: sha(1), At: time.Now()})
	repo, err := e.st.CreateRepo(ctx, store.NewRepo{URL: priv})
	if err != nil {
		t.Fatal(err)
	}
	refresh := func() store.Repo {
		t.Helper()
		rec := e.post(t, "/api/v1/repos/"+repo.Hash+"/refresh", "")
		var r store.Repo
		if rec.code != http.StatusOK || json.Unmarshal([]byte(rec.body), &r) != nil {
			t.Fatalf("refresh = %d %s", rec.code, rec.body)
		}
		return r
	}
	if r := refresh(); r.ReadStatus != store.ReadUnreadable {
		t.Fatalf("before the link = %s", r.ReadStatus)
	}
	if rec := e.link(t, "/api/v1", 7, e.start(t, "/api/v1")); rec.code != http.StatusOK {
		t.Fatalf("link = %d %s", rec.code, rec.body)
	}
	r := refresh()
	if r.ReadStatus != store.ReadOK || r.HasToken {
		t.Fatalf("after the link = %s, hasToken %v", r.ReadStatus, r.HasToken)
	}
	rules, err := e.st.GetRules(ctx, repo.Hash)
	if err != nil || len(rules.Verify) != 1 || rules.Verify[0] != "make test" {
		t.Fatalf("rules = %+v, %v", rules, err)
	}
	e.rd.mu.Lock()
	last := e.rd.tokens[len(e.rd.tokens)-1]
	e.rd.mu.Unlock()
	if last != instToken {
		t.Fatal("the commits were not read with the installation token")
	}
	refresh()
	e.app.mu.Lock()
	minted := e.app.tokens
	e.app.mu.Unlock()
	if minted != 1 {
		t.Fatalf("installation tokens minted = %d, want 1 kept in memory", minted)
	}

	// a repository the installation does not cover keeps reading anonymously
	pub, err := e.st.CreateRepo(ctx, store.NewRepo{URL: "https://github.com/octo/public"})
	if err != nil {
		t.Fatal(err)
	}
	rec := e.post(t, "/api/v1/repos/"+pub.Hash+"/refresh", "")
	e.rd.mu.Lock()
	last = e.rd.tokens[len(e.rd.tokens)-1]
	e.rd.mu.Unlock()
	if rec.code != http.StatusOK || last != "" {
		t.Fatalf("uncovered repo = %d, token %q", rec.code, last)
	}
	e.noSecret(t, "")
}
