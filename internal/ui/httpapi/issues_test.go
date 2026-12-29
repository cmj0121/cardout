package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/ui/httpapi"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// issuesAPI serves the open issues of octo/issues to apptest.AccessToken, and refuses any other token.
type issuesAPI struct {
	*pickerAPI
	mu     sync.Mutex
	issues []gitsrc.Issue
	err    error
	tokens []string
}

func (f *issuesAPI) RepoIssues(_ context.Context, token, fullName string) ([]gitsrc.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens = append(f.tokens, token)
	if f.err != nil {
		return nil, f.err
	}
	if token != apptest.AccessToken {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	if fullName != "octo/issues" {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	return f.issues, nil
}

func newIssuesAPI() *issuesAPI {
	return &issuesAPI{pickerAPI: newPickerAPI(), issues: []gitsrc.Issue{
		{Number: 4, Title: "  Crash   on start ", Body: "<!-- template note -->\r\nIt **breaks**.\r\n", URL: "https://github.com/octo/issues/issues/4", Labels: []string{"Bug", "p1"}},
		{Number: 5, Title: "Fix the crash", URL: "https://github.com/octo/issues/pull/5", Labels: []string{}, PullRequest: true},
		{Number: 6, Title: "Dark mode", Body: "Please.", URL: "https://github.com/octo/issues/issues/6", Labels: []string{"enhancement"}},
	}}
}

type issuesOut struct {
	Imported []core.Card `json:"imported"`
	Skipped  int         `json:"skipped"`
}

// importIssues posts the import of hash as the signed-in uitest.Octocat and returns the status and body.
func (e *pickerEnv) importIssues(t *testing.T, hash string, r uitest.Req) (int, string) {
	t.Helper()
	r.Method, r.Path = http.MethodPost, "/api/v1/repos/"+hash+"/issues/import"
	rec := e.Do(t, r)
	body := rec.Body.String()
	e.noToken(t, body)
	if strings.Contains(body, apptest.OwnToken) || strings.Contains(e.Logs.String(), apptest.OwnToken) {
		t.Fatalf("the repository token leaked into a response or the log")
	}
	return rec.Code, body
}

func (e *pickerEnv) signedIn() uitest.Req {
	return uitest.Req{Origin: uitest.Canonical, Cookies: []*http.Cookie{e.cookie}}
}

func linkedRepo(t *testing.T, st store.Store, url string) core.Repo {
	t.Helper()
	login := uitest.Octocat.Login
	r, err := st.CreateRepo(context.Background(), core.NewRepo{URL: url, TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestImportIssues(t *testing.T) {
	api := newIssuesAPI()
	e := newPickerEnv(t, api)
	repo := linkedRepo(t, e.St, "https://github.com/octo/issues")

	code, body := e.importIssues(t, repo.Hash, e.signedIn())
	if code != http.StatusOK {
		t.Fatalf("import = %d %s", code, body)
	}
	var out issuesOut
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Skipped != 0 || len(out.Imported) != 2 {
		t.Fatalf("import = %s", body)
	}
	want := []struct {
		typ, subject, summary string
		issue                 core.Issue
	}{
		{"bug", "Crash on start", "It **breaks**.", core.Issue{Number: 4, URL: "https://github.com/octo/issues/issues/4"}},
		{"task", "Dark mode", "Please.", core.Issue{Number: 6, URL: "https://github.com/octo/issues/issues/6"}},
	}
	for i, w := range want {
		c := out.Imported[i]
		if c.Status != "initial" || c.Type != w.typ || c.Subject != w.subject || c.Summary != w.summary || len(c.AC) != 0 {
			t.Errorf("card %d = %+v", i, c)
		}
		if c.Issue == nil || *c.Issue != w.issue {
			t.Errorf("card %d issue = %+v", i, c.Issue)
		}
		full, err := e.St.GetCard(context.Background(), c.Key)
		if err != nil {
			t.Fatal(err)
		}
		if a := full.Activity[0].Actor; a != (core.Actor{Kind: "human", Name: uitest.Octocat.Login}) {
			t.Errorf("card %d created by %+v", i, a)
		}
	}
	rec := e.Do(t, uitest.Req{Path: "/api/v1/cards/" + out.Imported[0].Key})
	if !strings.Contains(rec.Body.String(), `"issue":{"number":4,"url":"https://github.com/octo/issues/issues/4"}`) {
		t.Fatalf("GET card = %s", rec.Body.String())
	}
	if len(api.tokens) != 1 || api.tokens[0] != apptest.AccessToken {
		t.Fatalf("issues read with %d calls, want the borrowed token", len(api.tokens))
	}

	api.issues = append(api.issues, gitsrc.Issue{Number: 7, Title: "New", URL: "https://github.com/octo/issues/issues/7"})
	code, body = e.importIssues(t, repo.Hash, e.signedIn())
	if code != http.StatusOK {
		t.Fatalf("import again = %d %s", code, body)
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Skipped != 2 || len(out.Imported) != 1 || out.Imported[0].Issue.Number != 7 {
		t.Fatalf("import again = %s", body)
	}
	cards, err := e.St.ListCards(context.Background(), core.CardFilter{Repo: repo.Hash})
	if err != nil || len(cards) != 3 {
		t.Fatalf("cards = %d, %v", len(cards), err)
	}
}

func TestImportIssuesNeedsASession(t *testing.T) {
	api := newIssuesAPI()
	e := newPickerEnv(t, api)
	repo := linkedRepo(t, e.St, "https://github.com/octo/issues")
	for _, r := range []uitest.Req{
		{},                         // a local client, such as an agent, without a session
		{Origin: uitest.Canonical}, // a browser without a session
		{Header: map[string]string{"Authorization": "Bearer " + apptest.AccessToken}},
	} {
		if code, body := e.importIssues(t, repo.Hash, r); code != http.StatusUnauthorized {
			t.Errorf("import without a session = %d %s", code, body)
		}
	}
	if len(api.tokens) != 0 {
		t.Fatalf("GitHub was read %d times without a session", len(api.tokens))
	}

	off := &uitest.Auth{H: uitest.Guard(t, zerolog.Nop(), uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), server.WithGitHubAPI(api)), uitest.Listen)}
	rec := off.Do(t, uitest.Req{Method: http.MethodPost, Path: "/api/v1/repos/" + repo.Hash + "/issues/import"})
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "GitHub sign-in is not configured") {
		t.Fatalf("import with sign-in off = %d %s", rec.Code, rec.Body.String())
	}
}

func TestImportIssuesFailsWithoutCards(t *testing.T) {
	api := newIssuesAPI()
	e := newPickerEnv(t, api)
	ctx := context.Background()
	bare, err := e.St.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/bare"})
	if err != nil {
		t.Fatal(err)
	}
	own := apptest.OwnToken
	owned, err := e.St.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/owned", Token: &own})
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.St.CreateRepo(ctx, core.NewRepo{URL: "https://gitlab.com/octo/issues"})
	if err != nil {
		t.Fatal(err)
	}
	missing := linkedRepo(t, e.St, "https://github.com/octo/missing")
	limited := linkedRepo(t, e.St, "https://github.com/octo/issues")

	for _, tc := range []struct {
		name, hash string
		err        error
		code       int
		message    string
	}{
		{"no token", bare.Hash, nil, http.StatusConflict, "this repository has no GitHub token"},
		{"refused", owned.Hash, nil, http.StatusBadGateway, "GitHub refused the repository's token"},
		{"not github", other.Hash, nil, http.StatusBadRequest, "only a repository on github.com"},
		{"not found", missing.Hash, nil, http.StatusBadGateway, "GitHub cannot find the repository"},
		{"rate limited", limited.Hash, &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited}, http.StatusBadGateway, "rate limit"},
		{"too many", limited.Hash, &gitsrc.ReadError{Reason: gitsrc.ReasonTooLarge}, http.StatusBadGateway, "too many open issues"},
		{"unknown repo", "FFFFFFFF", nil, http.StatusNotFound, "not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api.err = tc.err
			code, body := e.importIssues(t, tc.hash, e.signedIn())
			if code != tc.code || !strings.Contains(body, tc.message) {
				t.Fatalf("import = %d %s, want %d %q", code, body, tc.code, tc.message)
			}
		})
	}
	for _, h := range []string{bare.Hash, owned.Hash, other.Hash, missing.Hash, limited.Hash} {
		if cards, err := e.St.ListCards(ctx, core.CardFilter{Repo: h}); err != nil || len(cards) != 0 {
			t.Errorf("repo %s has %d cards after a failed import, %v", h, len(cards), err)
		}
	}
	if !strings.Contains(strings.Join(api.tokens, " "), apptest.OwnToken) {
		t.Fatalf("the repository's own token was not used")
	}
}

func TestIssueCard(t *testing.T) {
	long := strings.Repeat("é", core.MaxSubject+5)
	got := httpapi.IssueCard(gitsrc.Issue{Number: 9, Title: long, Body: strings.Repeat("x", core.MaxSummary+1), URL: "https://github.com/o/r/issues/9", Labels: []string{"bugfix"}})
	if got.Type != "task" || len([]rune(got.Subject)) != core.MaxSubject || !strings.HasSuffix(got.Subject, "…") {
		t.Fatalf("long issue = %s %q", got.Type, got.Subject)
	}
	if len([]rune(got.Summary)) != core.MaxSummary {
		t.Fatalf("summary runes = %d", len([]rune(got.Summary)))
	}
	if got := httpapi.IssueCard(gitsrc.Issue{Number: 3, Title: " \t "}); got.Subject != "Issue #3" || got.Summary != "" {
		t.Fatalf("blank issue = %+v", got)
	}
	nonce := strings.Repeat("0a", 16)
	made := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	marked := httpapi.IssueCard(gitsrc.Issue{Number: 4, CreatedAt: made, Title: "x", Body: "text\r\n\r\n" + core.IssueMarker(apptest.KeyA(1), nonce)})
	if marked.MarkerKey != apptest.KeyA(1) || marked.MarkerNonce != nonce || marked.Summary != "text" || !marked.CreatedAt.Equal(made) {
		t.Fatalf("marked issue = %+v", marked)
	}
	if got := httpapi.IssueSummary("a\r\n<!--\nhidden\n-->\r\nb <!-- x --> c"); got != "a\n\nb  c" {
		t.Fatalf("summary = %q", got)
	}
}

// installIssuesAPI is uitest.Octocat's GitHub whose issues read only with the installation token.
type installIssuesAPI struct {
	*installAPI
	mu     sync.Mutex
	tokens []string
}

func (f *installIssuesAPI) RepoIssues(_ context.Context, token, fullName string) ([]gitsrc.Issue, error) {
	f.mu.Lock()
	f.tokens = append(f.tokens, token)
	f.mu.Unlock()
	if token != apptest.InstToken || fullName != "octo/issues" {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	return []gitsrc.Issue{{Number: 8, Title: "Private bug", URL: "https://github.com/octo/issues/issues/8", Labels: []string{"bug"}}}, nil
}

func newInstallIssuesEnv(t *testing.T) (*installEnv, *installIssuesAPI) {
	t.Helper()
	loop, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	api := &installIssuesAPI{installAPI: &installAPI{GitHub: uitest.GitHub{Account: uitest.Octocat}, admins: map[string]bool{"octo": true},
		installs: []gitsrc.UserInstallation{{ID: 7, Account: "octo", AccountID: 9919, AccountType: "Organization"}}}}
	rd := &apptest.InstallReader{Reader: apptest.NewReader(), Private: map[string]bool{}}
	ae := uitest.NewAuth(t, api, server.WithReader(rd), server.WithGitHubApp(&apptest.App{}, "whsec_test"), server.WithMergeCheck(loop, &wg))
	t.Cleanup(func() { stop(); wg.Wait() })
	return &installEnv{Auth: ae, api: api.installAPI, rd: rd, cookie: ae.SignIn(t)}, api
}

// TestImportIssuesInstallationUnavailable: when the workspace's installation cannot give a
// token, the import answers in GitHub's words without reading any issue.
func TestImportIssuesInstallationUnavailable(t *testing.T) {
	e, api := newInstallIssuesEnv(t)
	ctx := context.Background()
	repo, err := e.St.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/issues"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.St.LinkInstallation(ctx, core.DefaultWorkspace, core.Installation{ID: 9, Account: "gone"}); err != nil {
		t.Fatal(err)
	}
	rec := e.post(t, "/api/v1/repos/"+repo.Hash+"/issues/import", "")
	if rec.code != http.StatusBadGateway || !strings.Contains(rec.body, "GitHub cannot find the repository") {
		t.Fatalf("import = %d %s", rec.code, rec.body)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.tokens) != 0 {
		t.Fatalf("issues read %d times", len(api.tokens))
	}
}

// TestImportIssuesWithInstallation: a repository read only through the workspace's GitHub App
// installation, with no token of its own, imports its issues with the installation token.
func TestImportIssuesWithInstallation(t *testing.T) {
	e, api := newInstallIssuesEnv(t)
	repo, err := e.St.CreateRepo(context.Background(), core.NewRepo{URL: "https://github.com/octo/issues"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := e.link(t, "/api/v1", 7, e.start(t, "/api/v1")); rec.code != http.StatusOK {
		t.Fatalf("link = %d %s", rec.code, rec.body)
	}
	rec := e.post(t, "/api/v1/repos/"+repo.Hash+"/issues/import", "")
	var out issuesOut
	if rec.code != http.StatusOK || json.Unmarshal([]byte(rec.body), &out) != nil {
		t.Fatalf("import = %d %s", rec.code, rec.body)
	}
	if len(out.Imported) != 1 || out.Imported[0].Issue.Number != 8 || out.Imported[0].Type != "bug" {
		t.Fatalf("import = %s", rec.body)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.tokens) != 1 || api.tokens[0] != apptest.InstToken {
		t.Fatalf("issues read with %d calls, want the installation token", len(api.tokens))
	}
}
