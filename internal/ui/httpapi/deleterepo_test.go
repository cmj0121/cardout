package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

func TestDeleteRepoLocal(t *testing.T) {
	e := uitest.NewAPI(t)
	uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/a"}`, 201)
	uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/b"}`, 201)
	uitest.OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"gone"}`, 201)

	// A script or agent without an Origin is not a person on the board.
	if msg := uitest.AssertError(t, e.Do(t, "DELETE", "/api/v1/repos/"+apptest.RepoA, ""), "forbidden"); !strings.Contains(msg, "board") {
		t.Errorf("forbidden message = %q", msg)
	}
	if rec := e.DoOrigin(t, "DELETE", "/api/v1/repos/"+apptest.RepoA, ""); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete = %d %s, want 204", rec.Code, rec.Body.String())
	}
	repos := uitest.OK[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200)
	if len(repos) != 1 || repos[0].Hash != apptest.RepoB {
		t.Fatalf("repos after delete = %+v", repos)
	}
	uitest.AssertError(t, e.Do(t, "GET", "/api/v1/cards/CO-"+apptest.RepoA+"-1", ""), "not_found")
	uitest.AssertError(t, e.DoOrigin(t, "DELETE", "/api/v1/repos/"+apptest.RepoA, ""), "not_found")
}

func TestDeleteRepoSignedIn(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	if _, err := e.St.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/cmj/a"}); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/repos/" + apptest.RepoA
	if rec := e.Do(t, uitest.Req{Method: "DELETE", Path: path, Origin: uitest.Canonical}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("delete from the board signed out = %d, want 401", rec.Code)
	}
	if rec := e.Do(t, uitest.Req{Method: "DELETE", Path: path}); rec.Code != http.StatusConflict {
		t.Fatalf("delete without Origin = %d %s, want 409 forbidden", rec.Code, rec.Body.String())
	}
	s := e.SignIn(t)
	if rec := e.Do(t, uitest.Req{Method: "DELETE", Path: path, Origin: uitest.Canonical, Cookies: []*http.Cookie{s}}); rec.Code != http.StatusNoContent {
		t.Fatalf("delete signed in = %d %s, want 204", rec.Code, rec.Body.String())
	}
}

func TestDeleteRepoService(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)
	path := "/api/v1/repos/" + e.Repo
	for _, cl := range []uitest.SvcClient{
		{Name: "bearer", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Authorization": "Bearer " + uitest.SvcToken, "Origin": uitest.SvcPublic}},
		{Name: "session-as-bearer", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Authorization": "Bearer " + e.Owner.Value, "Origin": uitest.SvcPublic}},
		{Name: "none", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Origin": uitest.SvcPublic}},
	} {
		rec := e.Do(t, h, cl, "DELETE", path, "")
		if want := map[string]int{"bearer": 409, "session-as-bearer": 401, "none": 401}[cl.Name]; rec.Code != want {
			t.Errorf("%s delete = %d %s, want %d", cl.Name, rec.Code, rec.Body.String(), want)
		}
	}
	if _, err := store.FindRepo(context.Background(), e.St, e.Repo); err != nil {
		t.Fatalf("a refused delete removed the repo: %v", err)
	}
	session := uitest.SvcClient{Name: "session", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Origin": uitest.SvcPublic}, Cookie: e.Owner}
	if rec := e.Do(t, h, session, "DELETE", path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("session delete = %d %s, want 204", rec.Code, rec.Body.String())
	}
	if _, err := store.FindRepo(context.Background(), e.St, e.Repo); core.CodeOf(err) != core.NotFound {
		t.Fatalf("repo after delete: %v", err)
	}
}
