package httpapi_test

import (
	"encoding/json"
	"net/http"
	"slices"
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

func newReviewEnv(t *testing.T) *reviewEnv {
	t.Helper()
	gh := uitest.GitHub{Accounts: map[string]gitsrc.GitHubUser{"octocat": {ID: uitest.GhID("octocat"), Login: "octocat"}}}
	e := &reviewEnv{alerts: uitest.NewAlerts(t), rd: &apptest.CountingReader{Reader: apptest.NewReader()}}
	opts := []server.Option{server.WithAlerts(e.alerts.N), server.WithReader(e.rd), server.WithGitHubAPI(&closedAPI{}),
		server.WithAdmins(uitest.Admins(t, gh, "octocat"))}
	e.Tok = uitest.NewTok(t, opts...)
	return e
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

// TestRepoReviewImportAgain: importing over a repository that waits asks for no other review while its
// URL stays; another URL asks once more.
func TestRepoReviewImportAgain(t *testing.T) {
	const path, replace = "/api/v1/w/acme/import", "?on_conflict=replace&confirm=acme"
	const other = "https://github.com/o/other"
	for _, tc := range []struct {
		name, url string
		want      []string
	}{
		{"same URL", newURL, []string{}},
		{"another URL", other, []string{`Repository waits for review in workspace "acme" by "hubot": "hxxps[:]//github[.]com/o/other"` + reviewLink}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newReviewEnv(t)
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

// TestRepoReviewClosedGetsURL: the first URL of a repository that was rejected asks for a review,
// whoever gives it.
func TestRepoReviewClosedGetsURL(t *testing.T) {
	e := newReviewEnv(t)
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
