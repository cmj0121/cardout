package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// decide sends an admin's decision, approve or reject, on repository hash at url.
func decide(t *testing.T, e *uitest.Tok, cookie *http.Cookie, hash, action, url string) *httptest.ResponseRecorder {
	t.Helper()
	return e.Board(t, cookie, "POST", "/api/v1/admin/repos/"+hash+"/"+action, `{"url":"`+url+`"}`)
}

// TestReviewRepoAPI: the admin finds the pending repositories, decides on the URL they were shown,
// and an approval, not a rejection, starts the first read; the workspace's members see it live,
// and each decision is in the server-wide audit log once.
func TestReviewRepoAPI(t *testing.T) {
	rd := apptest.NewReader()
	e := uitest.NewTok(t, server.WithReader(rd))
	acme, err := e.St.WorkspaceID(t.Context(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	const url = "https://github.com/acme/wait"
	r, err := e.St.CreateRepo(t.Context(), core.NewRepo{URL: url, Workspace: acme, Pending: true})
	if err != nil {
		t.Fatal(err)
	}
	rd.SetFile(url, "version: 1\n")
	pending := func() (int, []core.AdminRepo) {
		t.Helper()
		o := uitest.Decode[core.AdminOverview](t, e.Board(t, e.Owner, "GET", "/api/v1/admin/overview", ""), http.StatusOK)
		rec := e.Board(t, e.Owner, "GET", "/api/v1/admin/repos?review=pending", "")
		return o.PendingRepos, uitest.Decode[struct {
			Repos []core.AdminRepo `json:"repos"`
		}](t, rec, http.StatusOK).Repos
	}
	if n, list := pending(); n != 1 || len(list) != 1 || list[0].Hash != r.Hash || core.Deref(list[0].URL) != url || list[0].Workspace != "acme" {
		t.Fatalf("pending = %d, %+v", n, list)
	}
	// one repository is read by its hash, whatever it is called now
	for q, want := range map[string]int{"?repo=" + r.Hash: 1, "?repo=0000000A": 0} {
		rec := e.Board(t, e.Owner, "GET", "/api/v1/admin/repos"+q, "")
		if got := uitest.Decode[struct{ Total int }](t, rec, http.StatusOK).Total; got != want {
			t.Errorf("%s: total = %d, want %d", q, got, want)
		}
	}
	uitest.WantError(t, e.Board(t, e.Owner, "GET", "/api/v1/admin/repos?repo=acme/wait", ""), http.StatusBadRequest, "invalid")

	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = e.Wrapped(t, srv.Listener.Addr().String())
	srv.Start()
	t.Cleanup(srv.Close)
	members := uitest.StreamAs(t, srv.URL+"/api/v1/w/acme/events", uitest.SecureCookie(e.Hubot))

	for _, action := range []string{"approve", "reject"} {
		path := "/api/v1/admin/repos/" + r.Hash + "/" + action
		for _, body := range []string{`{}`, `{"url":""}`, `{"url":null}`, `{"url":1}`, `{"url":"` + url + `","force":true}`} {
			uitest.WantError(t, e.Board(t, e.Owner, "POST", path, body), http.StatusBadRequest, "invalid")
		}
		uitest.WantError(t, decide(t, e, e.Owner, r.Hash, action, url+"2"), http.StatusConflict, "conflict")
		for _, hash := range []string{"0000000A", "workspaces", "%ff"} {
			uitest.WantError(t, decide(t, e, e.Owner, hash, action, url), http.StatusNotFound, "not_found")
		}
		// acme's owner, who is not a CardOut admin
		uitest.WantError(t, decide(t, e, e.Hubot, r.Hash, action, url), http.StatusConflict, "forbidden")
	}
	if n, _ := pending(); n != 1 {
		t.Fatalf("%d pending after the refusals", n)
	}

	got := uitest.Decode[core.AdminRepo](t, decide(t, e, e.Owner, r.Hash, "reject", url), http.StatusOK)
	if got.Review != core.ReviewRejected || core.Deref(got.ReviewedBy) != "octocat" || got.ReviewedAt == nil {
		t.Fatalf("rejected = %+v", got)
	}
	if c := members.Change(t); c.Kind != "repos" {
		t.Fatalf("acme's stream got %+v, want repos", c)
	}
	for range 2 { // the second changes nothing
		got = uitest.Decode[core.AdminRepo](t, decide(t, e, e.Owner, r.Hash, "approve", url), http.StatusOK)
		if got.Review != core.ReviewApproved || core.Deref(got.ReviewedBy) != "octocat" {
			t.Fatalf("approved = %+v", got)
		}
	}
	uitest.WaitUntil(t, "the first read", func() bool {
		repos, _, err := e.St.AdminRepos(t.Context(), core.AdminQuery{Workspace: "acme"})
		return err == nil && len(repos) == 1 && repos[0].ReadStatus == core.ReadOK
	})
	uitest.WantError(t, decide(t, e, e.Owner, r.Hash, "reject", url), http.StatusConflict, "conflict")
	if n, list := pending(); n != 0 || len(list) != 0 {
		t.Fatalf("pending after the decisions = %d, %+v", n, list)
	}
	if got := serverActions(t, e); !slices.Equal(got, []string{core.AuditRepoApprove, core.AuditRepoReject}) {
		t.Fatalf("server-wide audit = %v", got)
	}
	if rec := e.Board(t, e.Hubot, "GET", "/api/v1/w/acme/audit", ""); strings.Count(rec.Body.String(), `"repo.approve"`) != 1 || strings.Count(rec.Body.String(), `"repo.reject"`) != 1 {
		t.Fatalf("acme's audit = %s", rec.Body)
	}
}

// TestOnlyApprovalReads: rejecting a repository and approving one that is approved already read
// nothing from its remote.
func TestOnlyApprovalReads(t *testing.T) {
	rd := apptest.NewReader()
	e := uitest.NewTok(t, server.WithReader(rd))
	// approve approves a pending repository at url and waits for its first read
	approve := func(url string) string {
		t.Helper()
		r, err := e.St.CreateRepo(t.Context(), core.NewRepo{URL: url, Pending: true})
		if err != nil {
			t.Fatal(err)
		}
		uitest.Decode[core.AdminRepo](t, decide(t, e, e.Owner, r.Hash, "approve", url), http.StatusOK)
		uitest.WaitUntil(t, "the first read of "+url, func() bool {
			repos, _, err := e.St.AdminRepos(t.Context(), core.AdminQuery{Search: url})
			return err == nil && len(repos) == 1 && repos[0].ReadStatus == core.ReadOK
		})
		return r.Hash
	}
	const approved, rejected, last = "https://github.com/o/approved", "https://github.com/o/rejected", "https://github.com/o/last"
	hash := approve(approved)
	before := len(rd.Probed())
	uitest.Decode[core.AdminRepo](t, decide(t, e, e.Owner, hash, "approve", approved), http.StatusOK)
	r, err := e.St.CreateRepo(t.Context(), core.NewRepo{URL: rejected, Pending: true})
	if err != nil {
		t.Fatal(err)
	}
	uitest.Decode[core.AdminRepo](t, decide(t, e, e.Owner, r.Hash, "reject", rejected), http.StatusOK)
	approve(last) // a read queued by the two above would have run by the end of this one's
	for _, src := range rd.Probed()[before:] {
		if src.URL != last {
			t.Errorf("read %s, which no decision opened", src.URL)
		}
	}
}

// TestDeactivatedAdminCannotDecide: an admin whose account is deactivated, which the API itself
// refuses to do, decides nothing more.
func TestDeactivatedAdminCannotDecide(t *testing.T) {
	e := uitest.NewTok(t, server.WithAdmins(uitest.Admins(t, memberAPI, "hubot")))
	const url = "https://github.com/o/wait"
	r, err := e.St.CreateRepo(t.Context(), core.NewRepo{URL: url, Pending: true})
	if err != nil {
		t.Fatal(err)
	}
	// hubot is an admin until then: the refusal is for the URL
	uitest.WantError(t, decide(t, e, e.Hubot, r.Hash, "approve", url+"2"), http.StatusConflict, "conflict")
	if _, err := e.St.DeactivateUser(t.Context(), uitest.GhID("hubot")); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"approve", "reject"} {
		uitest.WantError(t, decide(t, e, e.Hubot, r.Hash, action, url), http.StatusUnauthorized, "unauthorized")
	}
	if repos, _, err := e.St.AdminRepos(t.Context(), core.AdminQuery{Review: core.ReviewPending}); err != nil || len(repos) != 1 {
		t.Fatalf("pending = %+v, %v", repos, err)
	}
}
