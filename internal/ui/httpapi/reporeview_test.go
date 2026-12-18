package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// reviewEnv is a Tok whose CardOut admin is octocat alone, counting the reads of remotes and telling
// the admins through alerts.
type reviewEnv struct {
	*uitest.Tok
	alerts *uitest.Alerts
	rd     *apptest.CountingReader
}

func newReviewEnv(t *testing.T, on bool) *reviewEnv {
	t.Helper()
	gh := uitest.GitHub{Accounts: map[string]gitsrc.GitHubUser{"octocat": {ID: uitest.GhID("octocat"), Login: "octocat"}}}
	e := &reviewEnv{alerts: uitest.NewAlerts(t), rd: &apptest.CountingReader{Reader: apptest.NewReader()}}
	opts := []server.Option{server.WithAlerts(e.alerts.N), server.WithReader(e.rd), server.WithGitHubAPI(&closedAPI{}),
		server.WithAdmins(uitest.Admins(t, gh, "octocat"))}
	if on {
		opts = append(opts, server.WithRepoReview())
	}
	e.Tok = uitest.NewTok(t, opts...)
	return e
}

// stored is the repository at url as the admin API shows it.
func (e *reviewEnv) stored(t *testing.T, url string) core.AdminRepo {
	t.Helper()
	repos, _, err := e.St.AdminRepos(t.Context(), core.AdminQuery{Search: url})
	if err != nil || len(repos) != 1 {
		t.Fatalf("repositories at %s = %+v, %v", url, repos, err)
	}
	return repos[0]
}

// withoutURL takes the URL off a repository created in workspace slug, as one from before URLs.
func (e *reviewEnv) withoutURL(t *testing.T, slug string) string {
	t.Helper()
	ws, err := e.St.WorkspaceID(t.Context(), slug)
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.St.CreateRepo(t.Context(), core.NewRepo{URL: "https://github.com/o/legacy", Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	apptest.ExecAt(t, e.Path, "UPDATE repos SET url = NULL WHERE hash = ?", r.Hash)
	return r.Hash
}

// board is a board file of one repository, hash named o/new at url; "" for none.
func board(t *testing.T, hash, url string) string {
	t.Helper()
	b := core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: "2026-06-01T00:00:00.000Z",
		Repositories: []core.BoardRepo{{Hash: hash, Name: "o/new", URL: core.NonEmpty(url), NextID: 1, ReadStatus: core.ReadUnknown, Cards: []core.BoardCard{}}}}
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const (
	newURL     = "https://github.com/o/new"
	inertURL   = `"hxxps[:]//github[.]com/o/new"`
	reviewLink = "\nReview: " + uitest.SvcPublic + "/#/admin/repos"
)

// TestRepoReviewEveryWayIn: with the review on, each way a repository enters leaves it pending and
// unread and sends one alert with its URL, unless a CardOut admin's board session or the static bearer
// token asked; an admin's agent token is reviewed. With it off, every repository is approved, and a
// new one alerts by its name.
func TestRepoReviewEveryWayIn(t *testing.T) {
	type caller struct {
		name, prefix, slug string
		asker, actor       string // in the review's alert, and in a new repository's
		reviewed, session  bool
		do                 func(t *testing.T, e *reviewEnv, method, path, body string) *httptest.ResponseRecorder
	}
	cookie := func(of func(*reviewEnv) *http.Cookie) func(*testing.T, *reviewEnv, string, string, string) *httptest.ResponseRecorder {
		return func(t *testing.T, e *reviewEnv, method, path, body string) *httptest.ResponseRecorder {
			return e.Board(t, of(e), method, path, body)
		}
	}
	agent := func(of func(*reviewEnv) *http.Cookie, prefix string) func(*testing.T, *reviewEnv, string, string, string) *httptest.ResponseRecorder {
		return func(t *testing.T, e *reviewEnv, method, path, body string) *httptest.ResponseRecorder {
			_, token := e.Mint(t, of(e), prefix+"/tokens", `{"name":"ci","access":"write","allRepos":true}`)
			return e.Bearer(t, token, method, path, body)
		}
	}
	owner := func(e *reviewEnv) *http.Cookie { return e.Owner }
	hubot := func(e *reviewEnv) *http.Cookie { return e.Hubot }
	const acme = "/api/v1/w/acme"
	callers := []caller{
		{"member's session", acme, "acme", "hubot", "hubot", true, true, cookie(hubot)},
		{"member's agent", acme, "acme", "hubot", "ci (hubot)", true, false, agent(hubot, acme)},
		{"admin's session", "/api/v1", "default", "", "octocat", false, true, cookie(owner)},
		{"admin's agent", "/api/v1", "default", "octocat", "ci (octocat)", true, false, agent(owner, "/api/v1")},
		{"static bearer", "/api/v1", "default", "", "octocat", false, false, func(t *testing.T, e *reviewEnv, method, path, body string) *httptest.ResponseRecorder {
			return e.Bearer(t, uitest.SvcToken, method, path, body)
		}},
	}
	ways := []struct {
		name    string
		isNew   bool // a repository that was not there before
		session bool // board sessions only
		call    func(t *testing.T, e *reviewEnv, c caller) (review string)
	}{
		{"create", true, false, func(t *testing.T, e *reviewEnv, c caller) string {
			return uitest.Decode[core.Repo](t, c.do(t, e, "POST", c.prefix+"/repos", `{"url":"`+newURL+`"}`), http.StatusCreated).Review
		}},
		{"first URL", false, false, func(t *testing.T, e *reviewEnv, c caller) string {
			hash := e.withoutURL(t, c.slug)
			return uitest.Decode[core.Repo](t, c.do(t, e, "PATCH", c.prefix+"/repos/"+hash, `{"url":"`+newURL+`"}`), http.StatusOK).Review
		}},
		{"GitHub import", true, true, func(t *testing.T, e *reviewEnv, c caller) string {
			out := uitest.Decode[struct {
				Results []struct {
					Status string
					Repo   core.Repo
				}
			}](t, c.do(t, e, "POST", c.prefix+"/github/import", `{"repos":["o/new"]}`), http.StatusOK)
			if len(out.Results) != 1 || out.Results[0].Status != "created" {
				t.Fatalf("import = %+v", out)
			}
			return out.Results[0].Repo.Review
		}},
		{"workspace import", true, true, func(t *testing.T, e *reviewEnv, c caller) string {
			file := board(t, "0000F00D", newURL)
			if p := preview(t, c.do(t, e, "POST", c.prefix+"/import?dry_run=true", file)); len(p.Added) != 1 {
				t.Fatalf("preview = %+v", p)
			}
			return preview(t, c.do(t, e, "POST", c.prefix+"/import", file)).Added[0].Review
		}},
	}
	for _, on := range []bool{true, false} {
		for _, c := range callers {
			for _, w := range ways {
				if w.session && !c.session {
					continue
				}
				name := map[bool]string{true: "on", false: "off"}[on] + "/" + c.name + "/" + w.name
				t.Run(name, func(t *testing.T) {
					e := newReviewEnv(t, on)
					review := w.call(t, e, c)
					got := e.stored(t, newURL)
					alerts := e.alerts.Sent(t)
					want, texts := core.ReviewApproved, []string{}
					switch {
					case on && c.reviewed:
						want = core.ReviewPending
						texts = []string{`Repository waits for review in workspace "` + c.slug + `" by "` + c.asker + `": ` + inertURL + reviewLink}
					case w.isNew:
						texts = []string{`New repository in workspace "` + c.slug + `" by "` + c.actor + `": "o/new"`}
					}
					if review != want || got.Review != want || got.Workspace != c.slug {
						t.Errorf("answered %s, stored %+v, want %s", review, got, want)
					}
					if by := core.Deref(got.ReviewRequestedBy); want == core.ReviewPending && by != c.asker || want == core.ReviewApproved && by != "" {
						t.Errorf("requested by %q", by)
					}
					if n := e.rd.Reads.Load(); want == core.ReviewPending && (n != 0 || got.ReadStatus != core.ReadUnknown) {
						t.Errorf("%d reads of a pending repository, now %s", n, got.ReadStatus)
					} else if want == core.ReviewApproved && n == 0 && (w.name == "create" || w.name == "first URL") {
						t.Error("an approved repository was not read")
					}
					if !slices.Equal(alerts, texts) {
						t.Errorf("alerts = %q, want %q", alerts, texts)
					}
				})
			}
		}
	}
}

// TestRepoReviewRefusesAsBefore: what the store refuses is refused with the review on, and alerts nothing.
func TestRepoReviewRefusesAsBefore(t *testing.T) {
	e := newReviewEnv(t, true)
	const repos = "/api/v1/w/acme/repos"
	uitest.Created[core.Repo](t, e.Board(t, e.Hubot, "POST", repos, `{"url":"`+newURL+`"}`))
	uitest.WantError(t, e.Board(t, e.Hubot, "POST", repos, `{"url":"`+newURL+`"}`), http.StatusConflict, "conflict")
	uitest.WantError(t, e.Board(t, e.Hubot, "POST", repos, `{"url":"https://git.example.com/o/new"}`), http.StatusBadRequest, "invalid")
	// the same URL again asks for nothing
	hash := e.stored(t, newURL).Hash
	uitest.Decode[core.Repo](t, e.Board(t, e.Hubot, "PATCH", repos+"/"+hash, `{"url":"`+newURL+`"}`), http.StatusOK)
	if got := e.alerts.Sent(t); len(got) != 1 {
		t.Errorf("alerts = %q, want one", got)
	}
}

// TestRepoReviewAlertMerges: the repositories one member adds within a burst go out in one message.
func TestRepoReviewAlertMerges(t *testing.T) {
	e := newReviewEnv(t, true)
	uitest.Created[core.Repo](t, e.Board(t, e.Hubot, "POST", "/api/v1/w/acme/repos", `{"url":"https://github.com/o/a"}`))
	if rec := e.Board(t, e.Hubot, "POST", "/api/v1/w/acme/github/import", `{"repos":["o/b"]}`); rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	want := []string{`2 repositories wait for review in workspace "acme" by "hubot": "hxxps[:]//github[.]com/o/a", "hxxps[:]//github[.]com/o/b"` + reviewLink}
	if got := e.alerts.Sent(t); !slices.Equal(got, want) {
		t.Errorf("alerts = %q, want %q", got, want)
	}
}

// TestRepoReviewImportAgain: importing over a repository that waits asks for no other review while its
// URL stays; another URL asks once more, even with the review off since. One without a URL is only new.
func TestRepoReviewImportAgain(t *testing.T) {
	const path, replace = "/api/v1/w/acme/import", "?on_conflict=replace&confirm=acme"
	const other = "https://github.com/o/other"
	for _, on := range []bool{true, false} {
		for _, tc := range []struct {
			name, url string
			want      []string
		}{
			{"same URL", newURL, []string{}},
			{"another URL", other, []string{`Repository waits for review in workspace "acme" by "hubot": "hxxps[:]//github[.]com/o/other"` + reviewLink}},
		} {
			t.Run(map[bool]string{true: "on", false: "off"}[on]+"/"+tc.name, func(t *testing.T) {
				e := newReviewEnv(t, on)
				acme, err := e.St.WorkspaceID(t.Context(), "acme")
				if err != nil {
					t.Fatal(err)
				}
				r, err := e.St.CreateRepo(t.Context(), core.NewRepo{URL: newURL, Workspace: acme, Pending: true})
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					p := preview(t, e.Board(t, e.Hubot, "POST", path+replace, board(t, r.Hash, tc.url)))
					if len(p.Replaced) != 1 || p.Replaced[0].Review != core.ReviewPending {
						t.Fatalf("import = %+v", p)
					}
				}
				if got := e.alerts.Sent(t); !slices.Equal(got, tc.want) {
					t.Errorf("alerts = %q, want %q", got, tc.want)
				}
			})
		}
	}
	t.Run("without a URL", func(t *testing.T) {
		e := newReviewEnv(t, true)
		if p := preview(t, e.Board(t, e.Hubot, "POST", path, board(t, "0000F00D", ""))); p.Added[0].Review != core.ReviewApproved {
			t.Errorf("import = %+v", p)
		}
		want := []string{`New repository in workspace "acme" by "hubot": "o/new"`}
		if got := e.alerts.Sent(t); !slices.Equal(got, want) {
			t.Errorf("alerts = %q, want %q", got, want)
		}
	})
}

// TestRepoReviewClosedGetsURL: the first URL of a repository that was rejected asks for a review with
// the setting off too, whoever gives it.
func TestRepoReviewClosedGetsURL(t *testing.T) {
	e := newReviewEnv(t, false)
	hash := e.withoutURL(t, "default")
	apptest.ExecAt(t, e.Path, "UPDATE repos SET review = 'rejected' WHERE hash = ?", hash)
	r := uitest.Decode[core.Repo](t, e.Board(t, e.Owner, "PATCH", "/api/v1/repos/"+hash, `{"url":"`+newURL+`"}`), http.StatusOK)
	if r.Review != core.ReviewPending || e.rd.Reads.Load() != 0 {
		t.Errorf("repository = %+v after %d reads", r, e.rd.Reads.Load())
	}
	want := []string{`Repository waits for review in workspace "default" by "octocat": ` + inertURL + reviewLink}
	if got := e.alerts.Sent(t); !slices.Equal(got, want) {
		t.Errorf("alerts = %q, want %q", got, want)
	}
}

// TestRepoReviewFirstURLAtOnce: of many patches giving a repository its first URL at once, the one
// that does asks for the review, and the alert lists the repository once.
func TestRepoReviewFirstURLAtOnce(t *testing.T) {
	e := newReviewEnv(t, true)
	hash := e.withoutURL(t, "acme")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			rec := e.Board(t, e.Hubot, "PATCH", "/api/v1/w/acme/repos/"+hash, `{"url":"`+newURL+`"}`)
			if rec.Code != http.StatusOK && rec.Code != http.StatusConflict {
				t.Errorf("patch = %d %s", rec.Code, rec.Body)
			}
		})
	}
	wg.Wait()
	want := []string{`Repository waits for review in workspace "acme" by "hubot": ` + inertURL + reviewLink}
	if got := e.alerts.Sent(t); !slices.Equal(got, want) {
		t.Errorf("alerts = %q, want %q", got, want)
	}
}

// TestRepoReviewServiceOnly: outside service mode, which has no admin panel, nothing is reviewed.
func TestRepoReviewServiceOnly(t *testing.T) {
	e := uitest.NewWS(t, server.WithRepoReview())
	r := uitest.Created[core.Repo](t, e.As(t, e.Owner, "POST", "/api/v1/repos", `{"url":"https://example.invalid/o/added"}`))
	if r.Review != core.ReviewApproved {
		t.Errorf("repository = %+v", r)
	}
}

// TestRepoReviewApproved: a member's repository is read once the admin approves it, and only then.
func TestRepoReviewApproved(t *testing.T) {
	e := newReviewEnv(t, true)
	r := uitest.Created[core.Repo](t, e.Board(t, e.Hubot, "POST", "/api/v1/w/acme/repos", `{"url":"`+strings.ToUpper("https")+`://GitHub.com/O/New.git","token":"ghp_x"}`))
	if core.Deref(r.URL) != newURL || r.TokenSource != core.TokenFromRepo || e.rd.Reads.Load() != 0 {
		t.Fatalf("repository = %+v after %d reads", r, e.rd.Reads.Load())
	}
	uitest.Decode[core.AdminRepo](t, decide(t, e.Tok, e.Owner, r.Hash, "approve", newURL), http.StatusOK)
	uitest.WaitUntil(t, "the first read", func() bool { return e.stored(t, newURL).ReadStatus == core.ReadOK })
}

// TestSessionRepoReview: the session read says a repository will wait only to a person on the board
// whose own would, and names the field for nobody else.
func TestSessionRepoReview(t *testing.T) {
	on, off := newReviewEnv(t, true), newReviewEnv(t, false)
	_, agent := on.Mint(t, on.Hubot, "/api/v1/w/acme/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	const path = "/api/v1/session"
	for _, tc := range []struct {
		name string
		rec  *httptest.ResponseRecorder
		want string // the raw field, "" when it is left out
	}{
		{"member", on.Board(t, on.Hubot, "GET", path, ""), "true"},
		{"admin", on.Board(t, on.Owner, "GET", path, ""), ""},
		{"signed out", on.Board(t, nil, "GET", path, ""), ""},
		{"static bearer", on.Bearer(t, uitest.SvcToken, "GET", path, ""), ""},
		{"member's agent", on.Bearer(t, agent, "GET", path, ""), ""},
		{"member, review off", off.Board(t, off.Hubot, "GET", path, ""), ""},
	} {
		got := uitest.Decode[map[string]json.RawMessage](t, tc.rec, http.StatusOK)
		if string(got["repoReview"]) != tc.want {
			t.Errorf("%s: session = %s, want repoReview %q", tc.name, tc.rec.Body, tc.want)
		}
	}
}
