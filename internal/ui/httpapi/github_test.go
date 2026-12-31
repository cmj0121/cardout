package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/ui/httpapi"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// pickerAPI is a GitHub account uitest.Octocat reaches through apptest.AccessToken: pages of its repo
// list, and per repository either a RepoInfo error, a hang until the deadline ("octo/slow")
// or the repository itself.
type pickerAPI struct {
	uitest.GitHub
	pages   map[int][]gitsrc.UserRepo
	next    map[int]int
	listErr error
	errs    map[string]error
}

func (f *pickerAPI) UserRepos(_ context.Context, token string, page int) ([]gitsrc.UserRepo, int, error) {
	if token != apptest.AccessToken {
		return nil, 0, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	if f.listErr != nil {
		return nil, 0, f.listErr
	}
	return f.pages[page], f.next[page], nil
}

func (f *pickerAPI) RepoInfo(ctx context.Context, token, fullName string) (gitsrc.UserRepo, error) {
	if token != apptest.AccessToken {
		return gitsrc.UserRepo{}, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	if fullName == "octo/slow" {
		<-ctx.Done()
		return gitsrc.UserRepo{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	}
	if err := f.errs[fullName]; err != nil {
		return gitsrc.UserRepo{}, err
	}
	return gitsrc.UserRepo{FullName: fullName, URL: "https://github.com/" + fullName}, nil
}

func newPickerAPI() *pickerAPI {
	return &pickerAPI{GitHub: uitest.GitHub{Account: uitest.Octocat}, errs: map[string]error{
		"octo/gone":    &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound},
		"octo/limited": &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited},
	}}
}

type pickerEnv struct {
	*uitest.Auth
	rd     *apptest.GatedReader
	stop   context.CancelFunc
	reads  *sync.WaitGroup
	cookie *http.Cookie
}

// newPickerEnv is a signed-in uitest.Octocat on a server whose merge loop runs until stop; first
// reads wait on rd.Open.
func newPickerEnv(t *testing.T, api gitsrc.GitHubAPI) *pickerEnv {
	t.Helper()
	loop, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	rd := &apptest.GatedReader{Reader: apptest.NewReader(), Open: make(chan struct{})}
	e := uitest.NewAuth(t, api, server.WithReader(rd), server.WithMergeCheck(loop, &wg))
	t.Cleanup(func() { stop(); wg.Wait() })
	return &pickerEnv{Auth: e, rd: rd, stop: stop, reads: &wg, cookie: e.SignIn(t)}
}

func (e *pickerEnv) importRepos(t *testing.T, names ...string) []httpapi.ImportResult {
	t.Helper()
	body, _ := json.Marshal(map[string][]string{"repos": names})
	rec := e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/github/import", Origin: uitest.Canonical, Body: string(body), Cookies: []*http.Cookie{e.cookie}})
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body.String())
	}
	e.noToken(t, rec.Body.String())
	var out struct{ Results []httpapi.ImportResult }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Results
}

func (e *pickerEnv) noToken(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, apptest.AccessToken) || strings.Contains(e.Logs.String(), apptest.AccessToken) {
		t.Fatalf("the GitHub token leaked into a response or the log")
	}
}

func TestGitHubPickerAuthDisabled(t *testing.T) {
	e := &uitest.Auth{H: uitest.Guard(t, zerolog.Nop(), uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), server.WithGitHubAPI(newPickerAPI())), uitest.Listen)}
	const want = `{"error":{"code":"not_found","message":"GitHub sign-in is not configured"}}`
	for _, r := range []uitest.Req{
		{Path: "/api/v1/github/repos"},
		{Method: "POST", Path: "/api/v1/github/import", Body: `{"repos":["octo/a"]}`},
		{Method: "POST", Path: "/api/v1/github/import", Origin: uitest.Canonical, Body: `{"repos":["octo/a"]}`},
	} {
		if rec := e.Do(t, r); rec.Code != http.StatusNotFound || rec.Body.String() != want {
			t.Errorf("%s %s = %d %s", r.Method, r.Path, rec.Code, rec.Body.String())
		}
	}
}

func TestGitHubRepoList(t *testing.T) {
	api := newPickerAPI()
	pushed := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	api.pages = map[int][]gitsrc.UserRepo{
		1: {
			{FullName: "Octo/Imported", URL: "https://github.com/Octo/Imported", Description: "old", Private: true, PushedAt: pushed},
			{FullName: "octo/fresh", URL: "https://github.com/octo/fresh"},
		},
		2: {{FullName: "octo/last", URL: "https://github.com/octo/last"}},
	}
	api.next = map[int]int{1: 2}
	e := newPickerEnv(t, api)
	imported, err := e.St.CreateRepo(context.Background(), core.NewRepo{URL: "https://github.com/octo/imported"})
	if err != nil {
		t.Fatal(err)
	}

	if rec := e.Do(t, uitest.Req{Path: "/api/v1/github/repos"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("list without a session = %d", rec.Code)
	}
	list := func(query string) *pickerList {
		t.Helper()
		rec := e.Do(t, uitest.Req{Path: "/api/v1/github/repos" + query, Cookies: []*http.Cookie{e.cookie}})
		if rec.Code != http.StatusOK {
			t.Fatalf("list%s = %d %s", query, rec.Code, rec.Body.String())
		}
		e.noToken(t, rec.Body.String())
		var out pickerList
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return &out
	}
	first := list("")
	want := fmt.Sprintf(`[{"fullName":"Octo/Imported","url":"https://github.com/Octo/Imported","private":true,"description":"old","pushedAt":"2026-11-01T10:00:00Z","imported":%q},`+
		`{"fullName":"octo/fresh","url":"https://github.com/octo/fresh","private":false,"description":"","pushedAt":null,"imported":null}]`, imported.Hash)
	if string(first.Repos) != want || first.NextPage == nil || *first.NextPage != 2 {
		t.Fatalf("page 1 = %s next %v", first.Repos, first.NextPage)
	}
	if last := list("?page=2"); !strings.Contains(string(last.Repos), "octo/last") || last.NextPage != nil {
		t.Fatalf("page 2 = %s next %v", last.Repos, last.NextPage)
	}
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/github/repos?page=0", Cookies: []*http.Cookie{e.cookie}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("page=0 = %d", rec.Code)
	}
	api.listErr = &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited}
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/github/repos", Cookies: []*http.Cookie{e.cookie}}); rec.Code != http.StatusBadGateway {
		t.Fatalf("rate-limited list = %d %s", rec.Code, rec.Body.String())
	}
	api.listErr = &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/github/repos", Cookies: []*http.Cookie{e.cookie}}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("list with a revoked token = %d %s", rec.Code, rec.Body.String())
	}
}

type pickerList struct {
	Repos    json.RawMessage `json:"repos"`
	NextPage *int            `json:"nextPage"`
}

func TestGitHubImport(t *testing.T) {
	e := newPickerEnv(t, newPickerAPI())
	ctx := context.Background()
	old, err := e.St.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/old"})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := e.St.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/mine", Token: new("own")})
	if err != nil {
		t.Fatal(err)
	}
	e.rd.SetFile("https://github.com/octo/private", "version: 1\ngit:\n  trailer: Card\n")

	res := e.importRepos(t, "octo/public", "octo/private", "Octo/Old", "octo/gone", "octo/limited", "octo/mine")
	want := []struct{ name, status, message string }{
		{"octo/public", "created", ""}, {"octo/private", "created", ""}, {"Octo/Old", "linked", ""},
		{"octo/gone", "error", "not found or no access"}, {"octo/limited", "error", "GitHub rate limit reached; try again later"},
		{"octo/mine", "exists", ""},
	}
	if len(res) != len(want) {
		t.Fatalf("results = %+v", res)
	}
	for i, w := range want {
		r := res[i]
		msg := ""
		if r.Message != nil {
			msg = *r.Message
		}
		if r.FullName != w.name || r.Status != w.status || msg != w.message || (r.Repo != nil) != (w.status != "error") {
			t.Errorf("result %d = %+v (message %q), want %+v", i, r, msg, w)
		}
	}
	if res[2].Repo.Hash != old.Hash || res[2].Repo.TokenSource != core.TokenFromLogin {
		t.Errorf("linked repo = %+v, want %s borrowing the sign-in token", res[2].Repo, old.Hash)
	}
	if r := res[5].Repo; r.Hash != mine.Hash || r.TokenSource != core.TokenFromRepo {
		t.Errorf("exists repo = %+v, want %s keeping its own token", r, mine.Hash)
	}
	if tok, err := e.St.RepoToken(ctx, mine.Hash); err != nil || tok != "own" {
		t.Errorf("RepoToken(%s) = %q, %v, want its own token kept", mine.Hash, tok, err)
	}
	created := []core.Repo{*res[0].Repo, *res[1].Repo, *res[2].Repo}
	for _, r := range created {
		if !r.HasToken || r.ReadStatus != core.ReadUnknown {
			t.Errorf("created %s: hasToken %v readStatus %s, want linked and not read yet", r.Hash, r.HasToken, r.ReadStatus)
		}
		if tok, err := e.St.RepoToken(ctx, r.Hash); err != nil || tok != apptest.AccessToken {
			t.Errorf("RepoToken(%s) = %v, want the account's token", r.Hash, err)
		}
	}

	close(e.rd.Open)
	for _, r := range created {
		uitest.WaitUntil(t, "first read of "+r.Hash, func() bool {
			got, err := store.FindRepo(ctx, e.St, r.Hash)
			return err == nil && got.ReadStatus == core.ReadOK
		})
	}
	for _, src := range e.rd.Probed() {
		if src.Token != apptest.AccessToken {
			t.Errorf("first read of %s did not use the linked token", src.URL)
		}
	}
	if rules, err := e.St.GetRules(ctx, res[1].Repo.Hash); err != nil || rules.Trailer != "Card" {
		t.Errorf("rules after the first read = %+v, %v", rules, err)
	}
	e.noToken(t, "")
}

// TestGitHubImportReplacesDeactivatedLink: importing a repository linked to another account leaves
// it as it is, until that account is deactivated: then it reads with the importer's sign-in.
func TestGitHubImportReplacesDeactivatedLink(t *testing.T) {
	e := newPickerEnv(t, newPickerAPI())
	close(e.rd.Open)
	ctx := context.Background()
	leaver := "leaver"
	if _, err := e.St.SignIn(ctx, core.GitHubAccount{UserID: uitest.GhID(leaver), Login: leaver, Token: "gho_leaver"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	old, err := e.St.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/old", TokenLogin: &leaver})
	if err != nil {
		t.Fatal(err)
	}
	if res := e.importRepos(t, "octo/old"); res[0].Status != "exists" {
		t.Fatalf("import of a linked repository = %+v, want exists", res[0])
	}
	if _, err := e.St.DeactivateUser(ctx, uitest.GhID(leaver)); err != nil {
		t.Fatal(err)
	}
	if res := e.importRepos(t, "octo/old"); res[0].Status != "linked" || res[0].Repo.LinkDeactivated {
		t.Fatalf("import once its account is deactivated = %+v, want linked", res[0])
	}
	if tok, err := e.St.RepoToken(ctx, old.Hash); err != nil || tok != apptest.AccessToken {
		t.Fatalf("RepoToken = %q, %v; want the importer's", tok, err)
	}
}

func TestGitHubImportRequests(t *testing.T) {
	e := newPickerEnv(t, newPickerAPI())
	for _, r := range []uitest.Req{
		{Method: "POST", Path: "/api/v1/github/import", Body: `{"repos":["octo/a"]}`},
		{Method: "POST", Path: "/api/v1/github/import", Origin: uitest.Canonical, Body: `{"repos":["octo/a"]}`},
	} {
		if rec := e.Do(t, r); rec.Code != http.StatusUnauthorized {
			t.Errorf("import without a session (origin %q) = %d", r.Origin, rec.Code)
		}
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf(`"octo/r%d"`, i)
	}
	for _, body := range []string{
		`{"repos":[]}`, `{}`, `{"repos":[` + strings.Join(many, ",") + `]}`, `{"repos":["octo/a","Octo/A"]}`,
		`{"repos":["octo"]}`, `{"repos":["octo/a/b"]}`, `{"repos":["oc_to/a"]}`, `{"repos":["octo/a"],"x":1}`,
	} {
		rec := e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/github/import", Origin: uitest.Canonical, Body: body, Cookies: []*http.Cookie{e.cookie}})
		uitest.AssertError(t, rec, "invalid")
	}
}

func TestGitHubImportItemDeadline(t *testing.T) {
	// The cap also covers the database write of the other two, so it leaves a slow machine room for that.
	old := httpapi.SetGitHubTimeout(2 * time.Second)
	t.Cleanup(func() { httpapi.SetGitHubTimeout(old) })
	e := newPickerEnv(t, newPickerAPI())
	start := time.Now()
	res := e.importRepos(t, "octo/slow", "octo/a", "octo/b")
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("import took %v", took)
	}
	if res[0].Status != "error" || res[0].Message == nil || *res[0].Message != "GitHub did not answer in time" ||
		res[1].Status != "created" || res[2].Status != "created" {
		t.Fatalf("results = %+v", res)
	}
}

func TestGitHubImportFirstReadsAreBoundedAndAwaited(t *testing.T) {
	e := newPickerEnv(t, newPickerAPI())
	res := e.importRepos(t, "octo/r1", "octo/r2", "octo/r3", "octo/r4", "octo/r5", "octo/r6")
	for _, r := range res {
		if r.Status != "created" {
			t.Fatalf("results = %+v", res)
		}
	}
	uitest.WaitUntil(t, "4 first reads in flight", func() bool { n, _ := e.rd.Counts(); return n == mergecheck.MaxBackgroundReads })
	time.Sleep(20 * time.Millisecond)
	if _, peak := e.rd.Counts(); peak != mergecheck.MaxBackgroundReads {
		t.Fatalf("peak first reads = %d, want %d", peak, mergecheck.MaxBackgroundReads)
	}

	e.stop()
	done := make(chan struct{})
	go func() { e.reads.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not wait for the first reads to end")
	}
	if n, _ := e.rd.Counts(); n != 0 {
		t.Fatalf("%d first reads still running after the WaitGroup", n)
	}
}

func TestGitHubImportEndsWhenShutdownStarts(t *testing.T) {
	e := newPickerEnv(t, newPickerAPI())
	stop, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	rec := e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/github/import", Origin: uitest.Canonical, Body: `{"repos":["octo/slow"]}`,
		Cookies: []*http.Cookie{e.cookie}, Ctx: reqctx.WithStop(context.Background(), stop)})
	if time.Since(start) > 5*time.Second || rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"error"`) {
		t.Fatalf("import after shutdown = %d %s in %v", rec.Code, rec.Body.String(), time.Since(start))
	}
}

func TestGitHubImportLogsUnreadableRepo(t *testing.T) {
	e := newPickerEnv(t, newPickerAPI())
	e.importRepos(t, "octo/gone")
	logs := e.Logs.String()
	for _, want := range []string{`"level":"warn"`, `"repo":"octo/gone"`, `"login":"octocat"`, `"reason":"not_found"`} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log lacks %s: %s", want, logs)
		}
	}
}

// privateReader reads a repository only with a token, as GitHub does a private one.
type privateReader struct{ *apptest.Reader }

func (p privateReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	if src.Token == "" {
		return "", &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	return p.Reader.Probe(ctx, src)
}

func TestGitHubLinkLogin(t *testing.T) {
	api := newPickerAPI()
	rd := privateReader{apptest.NewReader()}
	e := uitest.NewAuth(t, api, server.WithReader(rd))
	cookie := e.SignIn(t)
	ctx := context.Background()
	create := func(url string, in core.NewRepo) core.Repo {
		t.Helper()
		in.URL = url
		r, err := e.St.CreateRepo(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	imported := create("https://github.com/octo/imported", core.NewRepo{})
	gone := create("https://github.com/octo/gone", core.NewRepo{})
	own := create("https://github.com/octo/own", core.NewRepo{Token: new("own")})
	lab := create("https://gitlab.com/octo/lab", core.NewRepo{})
	for _, r := range []core.Repo{imported, gone} {
		if err := e.St.SetRepoRead(ctx, r.Hash, core.RepoRead{Status: core.ReadUnreadable, Error: "unreadable: not_found"}); err != nil {
			t.Fatal(err)
		}
	}
	link := func(hash string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		rec := e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/repos/" + hash + "/link-login", Origin: uitest.Canonical, Cookies: cookies})
		if strings.Contains(rec.Body.String(), apptest.AccessToken) || strings.Contains(e.Logs.String(), apptest.AccessToken) {
			t.Fatalf("the GitHub token leaked into a response or the log")
		}
		return rec
	}
	tokenOf := func(hash string) string {
		t.Helper()
		tok, err := e.St.RepoToken(ctx, hash)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}

	if rec := link(imported.Hash); rec.Code != http.StatusUnauthorized {
		t.Fatalf("link without a session = %d %s", rec.Code, rec.Body.String())
	}
	if tokenOf(imported.Hash) != "" {
		t.Fatal("a link without a session linked the repository")
	}

	rec := link(imported.Hash, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("link = %d %s", rec.Code, rec.Body.String())
	}
	var got core.Repo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.TokenSource != core.TokenFromLogin || got.ReadStatus != core.ReadOK || got.LastCheckAt == nil {
		t.Fatalf("linked repo = %+v, want read with the sign-in token", got)
	}
	if tokenOf(imported.Hash) != apptest.AccessToken {
		t.Fatal("the linked repository does not read with the sign-in token")
	}

	uitest.AssertError(t, link(gone.Hash, cookie), "invalid")
	if r, _ := store.FindRepo(ctx, e.St, gone.Hash); r.TokenSource != core.TokenNone {
		t.Fatalf("an unreadable repository was linked: %+v", r)
	}
	uitest.AssertError(t, link(own.Hash, cookie), "conflict")
	if tokenOf(own.Hash) != "own" {
		t.Fatal("a link replaced the repository's own token")
	}
	uitest.AssertError(t, link(lab.Hash, cookie), "invalid")
	uitest.AssertError(t, link("NOPE0000", cookie), "not_found")
}
