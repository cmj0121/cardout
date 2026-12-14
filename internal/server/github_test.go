package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

func (fakeGitHubAPI) UserRepos(context.Context, string, int) ([]gitsrc.UserRepo, int, error) {
	return nil, 0, &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported}
}

func (fakeGitHubAPI) RepoInfo(context.Context, string, string) (gitsrc.UserRepo, error) {
	return gitsrc.UserRepo{}, &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported}
}

func (fakeGitHubAPI) IssueOpen(context.Context, string, string, int) (bool, error) {
	return false, errors.New("unexpected issue read")
}

func (fakeGitHubAPI) CommentIssue(context.Context, string, string, int, string) error {
	return errors.New("unexpected issue comment")
}

func (fakeGitHubAPI) CloseIssue(context.Context, string, string, int, string) error {
	return errors.New("unexpected issue close")
}

func (fakeGitHubAPI) UserInstallations(context.Context, string) ([]gitsrc.UserInstallation, error) {
	return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported}
}

func (fakeGitHubAPI) OrgAdmin(context.Context, string, string) (bool, error) {
	return false, &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported}
}

func (fakeGitHubAPI) RepoIssues(context.Context, string, string) ([]gitsrc.Issue, error) {
	return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported}
}

// pickerAPI is a GitHub account octocat reaches through apptest.AccessToken: pages of its repo
// list, and per repository either a RepoInfo error, a hang until the deadline ("octo/slow")
// or the repository itself.
type pickerAPI struct {
	fakeGitHubAPI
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
	return &pickerAPI{fakeGitHubAPI: fakeGitHubAPI{user: octocat}, errs: map[string]error{
		"octo/gone":    &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound},
		"octo/limited": &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited},
	}}
}

// gatedReader holds every Probe until open is closed, counting the probes in flight.
type gatedReader struct {
	*apptest.Reader
	open chan struct{}

	mu             sync.Mutex
	inFlight, peak int
}

func (g *gatedReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	g.mu.Lock()
	g.inFlight++
	g.peak = max(g.peak, g.inFlight)
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.inFlight--
		g.mu.Unlock()
	}()
	select {
	case <-g.open:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return g.Reader.Probe(ctx, src)
}

func (g *gatedReader) counts() (int, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inFlight, g.peak
}

type pickerEnv struct {
	*authEnv
	rd     *gatedReader
	stop   context.CancelFunc
	reads  *sync.WaitGroup
	cookie *http.Cookie
}

// newPickerEnv is a signed-in octocat on a server whose merge loop runs until stop; first
// reads wait on rd.open.
func newPickerEnv(t *testing.T, api gitsrc.GitHubAPI) *pickerEnv {
	t.Helper()
	loop, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	rd := &gatedReader{Reader: apptest.NewReader(), open: make(chan struct{})}
	e := newAuthEnv(t, api, WithReader(rd), WithMergeCheck(loop, &wg))
	t.Cleanup(func() { stop(); wg.Wait() })
	return &pickerEnv{authEnv: e, rd: rd, stop: stop, reads: &wg, cookie: e.signIn(t)}
}

func (e *pickerEnv) importRepos(t *testing.T, names ...string) []importResult {
	t.Helper()
	body, _ := json.Marshal(map[string][]string{"repos": names})
	rec := e.do(t, req{method: "POST", path: "/api/v1/github/import", origin: canonical, body: string(body), cookies: []*http.Cookie{e.cookie}})
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body.String())
	}
	e.noToken(t, rec.Body.String())
	var out struct{ Results []importResult }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Results
}

func (e *pickerEnv) noToken(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, apptest.AccessToken) || strings.Contains(e.logs.String(), apptest.AccessToken) {
		t.Fatalf("the GitHub token leaked into a response or the log")
	}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestGitHubPickerAuthDisabled(t *testing.T) {
	e := &authEnv{h: newGuard(t, newTestServer(zerolog.Nop(), apptest.OpenStore(t), WithGitHubAPI(newPickerAPI())), "127.0.0.1:8080")}
	const want = `{"error":{"code":"not_found","message":"GitHub sign-in is not configured"}}`
	for _, r := range []req{
		{path: "/api/v1/github/repos"},
		{method: "POST", path: "/api/v1/github/import", body: `{"repos":["octo/a"]}`},
		{method: "POST", path: "/api/v1/github/import", origin: canonical, body: `{"repos":["octo/a"]}`},
	} {
		if rec := e.do(t, r); rec.Code != http.StatusNotFound || rec.Body.String() != want {
			t.Errorf("%s %s = %d %s", r.method, r.path, rec.Code, rec.Body.String())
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
	imported, err := e.st.CreateRepo(context.Background(), core.NewRepo{URL: "https://github.com/octo/imported"})
	if err != nil {
		t.Fatal(err)
	}

	if rec := e.do(t, req{path: "/api/v1/github/repos"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("list without a session = %d", rec.Code)
	}
	list := func(query string) *pickerList {
		t.Helper()
		rec := e.do(t, req{path: "/api/v1/github/repos" + query, cookies: []*http.Cookie{e.cookie}})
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
	if rec := e.do(t, req{path: "/api/v1/github/repos?page=0", cookies: []*http.Cookie{e.cookie}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("page=0 = %d", rec.Code)
	}
	api.listErr = &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited}
	if rec := e.do(t, req{path: "/api/v1/github/repos", cookies: []*http.Cookie{e.cookie}}); rec.Code != http.StatusBadGateway {
		t.Fatalf("rate-limited list = %d %s", rec.Code, rec.Body.String())
	}
	api.listErr = &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	if rec := e.do(t, req{path: "/api/v1/github/repos", cookies: []*http.Cookie{e.cookie}}); rec.Code != http.StatusUnauthorized {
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
	old, err := e.st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/old"})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := e.st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/mine", Token: new("own")})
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
	if tok, err := e.st.RepoToken(ctx, mine.Hash); err != nil || tok != "own" {
		t.Errorf("RepoToken(%s) = %q, %v, want its own token kept", mine.Hash, tok, err)
	}
	created := []core.Repo{*res[0].Repo, *res[1].Repo, *res[2].Repo}
	for _, r := range created {
		if !r.HasToken || r.ReadStatus != core.ReadUnknown {
			t.Errorf("created %s: hasToken %v readStatus %s, want linked and not read yet", r.Hash, r.HasToken, r.ReadStatus)
		}
		if tok, err := e.st.RepoToken(ctx, r.Hash); err != nil || tok != apptest.AccessToken {
			t.Errorf("RepoToken(%s) = %v, want the account's token", r.Hash, err)
		}
	}

	close(e.rd.open)
	for _, r := range created {
		waitUntil(t, "first read of "+r.Hash, func() bool {
			got, err := store.FindRepo(ctx, e.st, r.Hash)
			return err == nil && got.ReadStatus == core.ReadOK
		})
	}
	for _, src := range e.rd.Probed() {
		if src.Token != apptest.AccessToken {
			t.Errorf("first read of %s did not use the linked token", src.URL)
		}
	}
	if rules, err := e.st.GetRules(ctx, res[1].Repo.Hash); err != nil || rules.Trailer != "Card" {
		t.Errorf("rules after the first read = %+v, %v", rules, err)
	}
	e.noToken(t, "")
}

func TestGitHubImportRequests(t *testing.T) {
	e := newPickerEnv(t, newPickerAPI())
	for _, r := range []req{
		{method: "POST", path: "/api/v1/github/import", body: `{"repos":["octo/a"]}`},
		{method: "POST", path: "/api/v1/github/import", origin: canonical, body: `{"repos":["octo/a"]}`},
	} {
		if rec := e.do(t, r); rec.Code != http.StatusUnauthorized {
			t.Errorf("import without a session (origin %q) = %d", r.origin, rec.Code)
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
		rec := e.do(t, req{method: "POST", path: "/api/v1/github/import", origin: canonical, body: body, cookies: []*http.Cookie{e.cookie}})
		assertError(t, rec, "invalid")
	}
}

func TestGitHubImportItemDeadline(t *testing.T) {
	old := githubTimeout
	githubTimeout = 50 * time.Millisecond
	t.Cleanup(func() { githubTimeout = old })
	e := newPickerEnv(t, newPickerAPI())
	start := time.Now()
	res := e.importRepos(t, "octo/slow", "octo/a", "octo/b")
	if time.Since(start) > 2*time.Second {
		t.Fatalf("import took %v", time.Since(start))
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
	waitUntil(t, "4 first reads in flight", func() bool { n, _ := e.rd.counts(); return n == maxBackgroundReads })
	time.Sleep(20 * time.Millisecond)
	if _, peak := e.rd.counts(); peak != maxBackgroundReads {
		t.Fatalf("peak first reads = %d, want %d", peak, maxBackgroundReads)
	}

	e.stop()
	done := make(chan struct{})
	go func() { e.reads.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not wait for the first reads to end")
	}
	if n, _ := e.rd.counts(); n != 0 {
		t.Fatalf("%d first reads still running after the WaitGroup", n)
	}
}

func TestGitHubImportEndsWhenShutdownStarts(t *testing.T) {
	e := newPickerEnv(t, newPickerAPI())
	stop, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	rec := e.do(t, req{method: "POST", path: "/api/v1/github/import", origin: canonical, body: `{"repos":["octo/slow"]}`,
		cookies: []*http.Cookie{e.cookie}, ctx: context.WithValue(context.Background(), stopKey{}, stop)})
	if time.Since(start) > 5*time.Second || rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"error"`) {
		t.Fatalf("import after shutdown = %d %s in %v", rec.Code, rec.Body.String(), time.Since(start))
	}
}

func TestGitHubImportLogsUnreadableRepo(t *testing.T) {
	e := newPickerEnv(t, newPickerAPI())
	e.importRepos(t, "octo/gone")
	logs := e.logs.String()
	for _, want := range []string{`"level":"warn"`, `"repo":"octo/gone"`, `"login":"octocat"`, `"reason":"not_found"`} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log lacks %s: %s", want, logs)
		}
	}
}

func TestReadLaterAfterDrainIsDropped(t *testing.T) {
	rd := &gatedReader{Reader: apptest.NewReader(), open: make(chan struct{})}
	for range 50 {
		loop, stop := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		mc := NewMergeChecker(apptest.OpenStore(t), rd, NewBroker(zerolog.Nop()), zerolog.Nop())
		mc.loop = loop
		wg.Go(func() {
			mc.Run(loop)
			mc.drain()
		})
		var callers sync.WaitGroup
		for range 4 {
			callers.Go(func() { mc.readLater("NOPE") })
		}
		stop()
		wg.Wait()
		mc.readLater("NOPE")
		callers.Wait()
	}
	if n, _ := rd.counts(); n != 0 {
		t.Fatalf("%d reads running after drain", n)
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
	e := newAuthEnv(t, api, WithReader(rd))
	cookie := e.signIn(t)
	ctx := context.Background()
	create := func(url string, in core.NewRepo) core.Repo {
		t.Helper()
		in.URL = url
		r, err := e.st.CreateRepo(ctx, in)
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
		if err := e.st.SetRepoRead(ctx, r.Hash, core.RepoRead{Status: core.ReadUnreadable, Error: "unreadable: not_found"}); err != nil {
			t.Fatal(err)
		}
	}
	link := func(hash string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		rec := e.do(t, req{method: "POST", path: "/api/v1/repos/" + hash + "/link-login", origin: canonical, cookies: cookies})
		if strings.Contains(rec.Body.String(), apptest.AccessToken) || strings.Contains(e.logs.String(), apptest.AccessToken) {
			t.Fatalf("the GitHub token leaked into a response or the log")
		}
		return rec
	}
	tokenOf := func(hash string) string {
		t.Helper()
		tok, err := e.st.RepoToken(ctx, hash)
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

	assertError(t, link(gone.Hash, cookie), "invalid")
	if r, _ := store.FindRepo(ctx, e.st, gone.Hash); r.TokenSource != core.TokenNone {
		t.Fatalf("an unreadable repository was linked: %+v", r)
	}
	assertError(t, link(own.Hash, cookie), "conflict")
	if tokenOf(own.Hash) != "own" {
		t.Fatal("a link replaced the repository's own token")
	}
	assertError(t, link(lab.Hash, cookie), "invalid")
	assertError(t, link("NOPE0000", cookie), "not_found")
}
