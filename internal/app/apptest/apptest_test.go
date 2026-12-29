package apptest

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

// The store names its first repositories RepoA, RepoB and RepoC, and PassedIn leaves a passed
// card on the base SHA(1).
func TestStoreFixtures(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	st := OpenStoreAt(t, path)
	for i, want := range []string{RepoA, RepoB, RepoC} {
		r, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/r" + string(rune('a'+i))})
		if err != nil || r.Hash != want {
			t.Fatalf("repo %d = %q, %v; want %q", i, r.Hash, err, want)
		}
	}
	key := PassedIn(t, st, RepoA)
	c, err := st.GetCard(ctx, key)
	if err != nil || key != KeyA(1) || c.Status != "verifying" || c.VerifyBase == nil || *c.VerifyBase != SHA(1) {
		t.Fatalf("passed card %s = %+v, %v", key, c, err)
	}
	ExecAt(t, path, "INSERT INTO workspaces (slug, name, created_at) VALUES ('acme', 'Acme', 't')")
	if id, err := st.WorkspaceID(ctx, "acme"); err != nil || id == core.DefaultWorkspace {
		t.Fatalf("workspace acme = %d, %v", id, err)
	}
	if r, err := OpenStore(t).CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/other"}); err != nil || r.Hash != RepoA {
		t.Fatalf("a second store's first repo = %q, %v", r.Hash, err)
	}
}

func TestReader(t *testing.T) {
	ctx := context.Background()
	const url = "https://github.com/octo/repo"
	src := gitsrc.Source{URL: url}
	rd := NewReader()
	if b, err := rd.Probe(ctx, src); err != nil || b != "main" {
		t.Fatalf("Probe = %q, %v", b, err)
	}
	if _, err := rd.Head(ctx, src, "main"); !unreadable(err, gitsrc.ReasonUnsupported) {
		t.Fatalf("Head without history = %v", err)
	}
	if text, err := rd.ReadFile(ctx, src, "main", ".cardout.yaml"); err != nil || text != nil {
		t.Fatalf("ReadFile without a file = %q, %v", text, err)
	}
	rd.SetFile(url, "version: 1\n")
	if text, _ := rd.ReadFile(ctx, src, "main", ".cardout.yaml"); string(text) != "version: 1\n" {
		t.Fatalf("ReadFile = %q", text)
	}
	rd.DropFile(url)
	if text, _ := rd.ReadFile(ctx, src, "main", ".cardout.yaml"); text != nil {
		t.Fatalf("ReadFile after DropFile = %q", text)
	}

	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for n := 1; n <= 3; n++ {
		rd.Push(url, gitsrc.Commit{SHA: SHA(n), At: at.Add(time.Duration(n) * time.Hour)})
	}
	if head, err := rd.Head(ctx, src, "main"); err != nil || head != SHA(3) {
		t.Fatalf("Head = %q, %v", head, err)
	}
	if cs, err := rd.Range(ctx, src, SHA(1), "main", "Cardout"); err != nil || len(cs) != 2 || cs[0].SHA != SHA(3) {
		t.Fatalf("Range from 1 = %+v, %v", cs, err)
	}
	if _, err := rd.Range(ctx, src, SHA(9), "main", "Cardout"); !unreadable(err, gitsrc.ReasonNotFound) {
		t.Fatalf("Range from an unknown base = %v", err)
	}
	cs, next, err := rd.Commits(ctx, src, "main", "Cardout", at.Add(2*time.Hour), gitsrc.Cursor{})
	if err != nil || len(cs) != 2 || next.SHA != SHA(3) {
		t.Fatalf("Commits since = %+v, %+v, %v", cs, next, err)
	}
	if cs, _, _ = rd.Commits(ctx, src, "main", "Cardout", time.Time{}, gitsrc.Cursor{SHA: SHA(2)}); len(cs) != 1 || cs[0].SHA != SHA(3) {
		t.Fatalf("Commits after the cursor = %+v", cs)
	}
	if len(rd.Scans) != 2 || rd.Scans[1].SHA != SHA(2) {
		t.Fatalf("Scans = %+v", rd.Scans)
	}

	boom := errors.New("boom")
	rd.ScanErr = boom
	if _, err := rd.Range(ctx, src, SHA(1), "main", "Cardout"); err != boom {
		t.Fatalf("Range with ScanErr = %v", err)
	}
	if _, _, err := rd.Commits(ctx, src, "main", "Cardout", at, gitsrc.Cursor{}); err != boom {
		t.Fatalf("Commits with ScanErr = %v", err)
	}
	rd.SetErr(url, boom)
	if _, err := rd.Probe(ctx, src); err != boom {
		t.Fatalf("Probe with an error = %v", err)
	}
	if _, err := rd.Head(ctx, src, "main"); err != boom {
		t.Fatalf("Head with an error = %v", err)
	}
	if _, err := rd.ReadFile(ctx, src, "main", ".cardout.yaml"); err != boom {
		t.Fatalf("ReadFile with an error = %v", err)
	}
	rd.SetErr(url, nil)
	if _, err := rd.Probe(ctx, src); err != nil {
		t.Fatalf("Probe after the error = %v", err)
	}
	if got := rd.Probed(); len(got) != 3 || got[0].URL != url {
		t.Fatalf("Probed = %+v", got)
	}
}

func unreadable(err error, reason string) bool {
	e, ok := errors.AsType[*gitsrc.ReadError](err)
	return ok && e.Reason == reason
}

// A private repository reads only with the installation token; every token asked with is kept.
func TestInstallReader(t *testing.T) {
	ctx := context.Background()
	const url = "https://github.com/octo/private"
	rd := &InstallReader{Reader: NewReader(), Private: map[string]bool{url: true}}
	anon, inst := gitsrc.Source{URL: url}, gitsrc.Source{URL: url, Token: InstToken}
	if _, err := rd.Probe(ctx, anon); !unreadable(err, gitsrc.ReasonNotFound) {
		t.Fatalf("anonymous Probe = %v", err)
	}
	if _, err := rd.ReadFile(ctx, anon, "main", ".cardout.yaml"); !unreadable(err, gitsrc.ReasonNotFound) {
		t.Fatalf("anonymous ReadFile = %v", err)
	}
	if _, _, err := rd.Commits(ctx, anon, "main", "Cardout", time.Time{}, gitsrc.Cursor{}); !unreadable(err, gitsrc.ReasonNotFound) {
		t.Fatalf("anonymous Commits = %v", err)
	}
	if _, err := rd.Probe(ctx, inst); err != nil {
		t.Fatalf("Probe with the installation token = %v", err)
	}
	if _, err := rd.ReadFile(ctx, inst, "main", ".cardout.yaml"); err != nil {
		t.Fatalf("ReadFile with the installation token = %v", err)
	}
	if _, _, err := rd.Commits(ctx, inst, "main", "Cardout", time.Time{}, gitsrc.Cursor{}); err != nil {
		t.Fatalf("Commits with the installation token = %v", err)
	}
	if got := strings.Join(rd.Tokens, ","); got != ",,,"+InstToken+","+InstToken+","+InstToken {
		t.Fatalf("Tokens = %q", got)
	}
}

func TestApp(t *testing.T) {
	ctx := context.Background()
	app := &App{}
	if slug, _ := app.Slug(ctx); slug == "" {
		t.Fatal("no slug")
	}
	if id, err := app.ClientID(ctx); err != nil || id != ClientID {
		t.Fatalf("ClientID = %q, %v", id, err)
	}
	app.AppClientID = "Iv23other"
	if id, _ := app.ClientID(ctx); id != "Iv23other" {
		t.Fatalf("ClientID set = %q", id)
	}
	boom := errors.New("boom")
	app.ClientErr = boom
	if _, err := app.ClientID(ctx); err != boom || app.ClientAsks != 3 {
		t.Fatalf("ClientID failing = %v after %d asks", err, app.ClientAsks)
	}

	if _, err := app.InstallationToken(ctx, 8); !unreadable(err, gitsrc.ReasonNotFound) {
		t.Fatalf("an unknown installation = %v", err)
	}
	tok, err := app.InstallationToken(ctx, 7)
	if err != nil || tok.Token != InstToken || app.Mints != 1 {
		t.Fatalf("InstallationToken = %+v, %v after %d mints", tok, err, app.Mints)
	}
	if _, err := app.InstallationRepos(ctx, "other"); !unreadable(err, gitsrc.ReasonAuth) {
		t.Fatalf("repos with another token = %v", err)
	}
	if names, err := app.InstallationRepos(ctx, InstToken); err != nil || len(names) != 2 {
		t.Fatalf("InstallationRepos = %v, %v", names, err)
	}

	app.Files = []gitsrc.PullFile{{Filename: "a.go"}}
	if pr, err := app.PullRequest(ctx, InstToken, "octo/private", 1); err != nil || pr.HeadSHA != SHA(9) || pr.ChangedFiles != 1 {
		t.Fatalf("PullRequest = %+v, %v", pr, err)
	}
	app.Changed = 5
	if pr, _ := app.PullRequest(ctx, InstToken, "octo/private", 1); pr.ChangedFiles != 5 {
		t.Fatalf("ChangedFiles = %d, want 5", pr.ChangedFiles)
	}
	if _, err := app.PullRequest(ctx, "other", "octo/private", 1); !unreadable(err, gitsrc.ReasonNotFound) {
		t.Fatalf("PullRequest with another token = %v", err)
	}
	if fs, err := app.PullFiles(ctx, InstToken, "octo/private", 1); err != nil || len(fs) != 1 {
		t.Fatalf("PullFiles = %v, %v", fs, err)
	}
	if _, err := app.PullFiles(ctx, "other", "octo/private", 1); !unreadable(err, gitsrc.ReasonNotFound) {
		t.Fatalf("PullFiles with another token = %v", err)
	}
	app.Files = make([]gitsrc.PullFile, gitsrc.MaxPullFiles+1)
	if _, err := app.PullFiles(ctx, InstToken, "octo/private", 1); !unreadable(err, gitsrc.ReasonTooLarge) {
		t.Fatalf("too many files = %v", err)
	}
	st := gitsrc.CommitStatus{State: "success", Context: "cardout/guard"}
	if err := app.SetCommitStatus(ctx, InstToken, "octo/private", SHA(9), st); err != nil || len(app.Statuses) != 1 ||
		app.Statuses[0].Repo != "octo/private" || app.Statuses[0].State != "success" {
		t.Fatalf("SetCommitStatus = %v, %+v", err, app.Statuses)
	}
	app.Err = boom
	if _, err := app.PullRequest(ctx, InstToken, "octo/private", 1); err != boom {
		t.Fatalf("PullRequest failing = %v", err)
	}
	if _, err := app.PullFiles(ctx, InstToken, "octo/private", 1); err != boom {
		t.Fatalf("PullFiles failing = %v", err)
	}
	if err := app.SetCommitStatus(ctx, InstToken, "octo/private", SHA(9), st); err != boom || len(app.Statuses) != 1 {
		t.Fatalf("SetCommitStatus failing = %v, %+v", err, app.Statuses)
	}
}

func TestIssueAPI(t *testing.T) {
	ctx := context.Background()
	api := NewIssueAPI()
	if err := api.CommentIssue(ctx, "other", "octo/issues", 4, "hi"); err == nil {
		t.Fatal("a write with another token passed")
	}
	if err := api.CommentIssue(ctx, OwnToken, "octo/elsewhere", 4, "hi"); !unreadable(err, gitsrc.ReasonNotFound) {
		t.Fatalf("a write to another repository = %v", err)
	}
	if open, err := api.IssueOpen(ctx, OwnToken, "octo/issues", 4); err != nil || !open {
		t.Fatalf("IssueOpen = %v, %v", open, err)
	}
	if err := api.CommentIssue(ctx, OwnToken, "octo/issues", 4, "hi"); err != nil {
		t.Fatal(err)
	}
	if err := api.CloseIssue(ctx, OwnToken, "octo/issues", 4, "completed"); err != nil {
		t.Fatal(err)
	}
	if open, _ := api.IssueOpen(ctx, OwnToken, "octo/issues", 4); open {
		t.Fatal("the closed issue is still open")
	}
	want := "open? #4|comment #4 hi|close #4 completed|open? #4"
	if got := strings.Join(api.Take(), "|"); got != want {
		t.Fatalf("calls = %q, want %q", got, want)
	}
	if got := api.Take(); len(got) != 0 {
		t.Fatalf("calls after Take = %q", got)
	}
	boom := errors.New("boom")
	api.Fail = boom
	if _, err := api.IssueOpen(ctx, OwnToken, "octo/issues", 4); err != boom {
		t.Fatalf("IssueOpen failing = %v", err)
	}
	if err := api.CloseIssue(ctx, OwnToken, "octo/issues", 4, "completed"); err != boom {
		t.Fatalf("CloseIssue failing = %v", err)
	}
}

// A created issue is numbered and listed with its body, also when its answer was lost; a failed
// create makes none.
func TestIssueAPICreate(t *testing.T) {
	ctx := context.Background()
	api := NewIssueAPI()
	start := time.Now()
	is, err := api.CreateIssue(ctx, OwnToken, "octo/issues", "One", "first")
	if err != nil || is.Number != 101 || is.URL != "https://github.com/octo/issues/issues/101" {
		t.Fatalf("CreateIssue = %+v, %v", is, err)
	}
	api.LoseCreate = true
	if _, err := api.CreateIssue(ctx, OwnToken, "octo/issues", "Two", "second"); !unreadable(err, gitsrc.ReasonNetwork) {
		t.Fatalf("a lost create = %v", err)
	}
	boom := errors.New("boom")
	api.FailCreate = boom
	if _, err := api.CreateIssue(ctx, OwnToken, "octo/issues", "Three", "third"); err != boom {
		t.Fatalf("a failed create = %v", err)
	}
	got, err := api.IssuesCreatedSince(ctx, OwnToken, "octo/issues", start)
	if err != nil || len(got) != 2 || got[0].Body != "first" || got[1].Number != 102 || got[1].Body != "second" {
		t.Fatalf("IssuesCreatedSince = %+v, %v", got, err)
	}
	if got, err := api.IssuesCreatedSince(ctx, OwnToken, "octo/issues", time.Now().Add(time.Hour)); err != nil || len(got) != 0 {
		t.Fatalf("IssuesCreatedSince later = %+v, %v", got, err)
	}
	want := "create One|create Two|create Three|list issues|list issues"
	if got := strings.Join(api.Take(), "|"); got != want {
		t.Fatalf("calls = %q, want %q", got, want)
	}
	if _, err := api.CreateIssue(ctx, "other", "octo/issues", "x", ""); err == nil {
		t.Fatal("a create with another token passed")
	}
	api.Fail = boom
	if _, err := api.IssuesCreatedSince(ctx, OwnToken, "octo/issues", start); err != boom {
		t.Fatalf("IssuesCreatedSince failing = %v", err)
	}
}

// The endpoint spends each refresh token as it answers, and refuses any other.
func TestRefresh(t *testing.T) {
	ctx := context.Background()
	gh := NewRefresh(t)
	tok, err := gh.Exchange(ctx, "ghr_0")
	if err != nil || tok.AccessToken != "ghu_1" || tok.RefreshToken != "ghr_1" {
		t.Fatalf("Exchange = %+v, %v", tok, err)
	}
	if _, err := gh.Exchange(ctx, "ghr_0"); err == nil {
		t.Fatal("a spent refresh token was taken again")
	} else if re, ok := errors.AsType[*oauth2.RetrieveError](err); !ok || re.ErrorCode != "bad_refresh_token" {
		t.Fatalf("a spent refresh token = %v", err)
	}
	if gh.Count() != 2 {
		t.Fatalf("Count = %d, want 2", gh.Count())
	}
}

func TestLogBufAndChannels(t *testing.T) {
	logs := &LogBuf{}
	logger := zerolog.New(logs)
	go logger.Info().Msg("hello")
	WaitLog(t, logs, `"message":"hello"`)

	ch := make(chan int, 1)
	AssertEmpty(t, ch)
	ch <- 7
	if got := Recv(t, ch); got != 7 {
		t.Fatalf("Recv = %d", got)
	}
}

// A gated probe waits until the gate opens, or until its context ends.
func TestGatedReader(t *testing.T) {
	rd := &GatedReader{Reader: NewReader(), Open: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 2)
	for _, c := range []context.Context{ctx, context.Background()} {
		go func() { _, err := rd.Probe(c, gitsrc.Source{URL: "https://github.com/octo/repo"}); done <- err }()
	}
	deadline := time.Now().Add(5 * time.Second)
	for n, _ := rd.Counts(); n != 2; n, _ = rd.Counts() {
		if time.Now().After(deadline) {
			t.Fatalf("probes in flight = %d, want 2", n)
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("the cancelled probe = %v", err)
	}
	close(rd.Open)
	if err := <-done; err != nil {
		t.Fatalf("the probe after the gate opened = %v", err)
	}
	if n, peak := rd.Counts(); n != 0 || peak != 2 {
		t.Fatalf("in flight = %d, peak = %d; want 0 and 2", n, peak)
	}
}

// An installed store links installation 7 to acme, whose private repository the App covers.
func TestInstalled(t *testing.T) {
	ctx := context.Background()
	e := NewInstalled(t)
	inst, err := e.Store.WorkspaceInstallation(ctx, e.Acme)
	if err != nil || inst.ID != 7 || e.Acme == core.DefaultWorkspace {
		t.Fatalf("installation of acme (%d) = %+v, %v", e.Acme, inst, err)
	}
	if _, err := e.Reader.Probe(ctx, gitsrc.Source{URL: HookURL}); !unreadable(err, gitsrc.ReasonNotFound) {
		t.Fatalf("an anonymous read of the private repository = %v", err)
	}
	ExecAt(t, e.Path, "UPDATE workspaces SET name = 'ACME' WHERE slug = 'acme'")
}

// Every call of a FakeStore answers its Err, and no error without one.
func TestFakeStore(t *testing.T) {
	boom := errors.New("boom")
	iface := reflect.TypeFor[store.Store]()
	for i := range iface.NumMethod() {
		m := iface.Method(i)
		for _, st := range []FakeStore{{}, {Err: boom}} {
			out := CallStore(st, m)
			if len(out) == 0 || !out[len(out)-1].Type().Implements(reflect.TypeFor[error]()) {
				continue // MultiWorkspace answers no error
			}
			if err, _ := out[len(out)-1].Interface().(error); err != st.Err {
				t.Errorf("%s with Err %v = %v", m.Name, st.Err, err)
			}
		}
	}
	if c, _ := (FakeStore{}).GetCard(context.Background(), "any"); c.Key != KeyA(1) || c.Repo != RepoA {
		t.Fatalf("GetCard = %+v, want card 1 of RepoA", c)
	}
}
