package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

func TestRenameRepoLocal(t *testing.T) {
	e := uitest.NewAPI(t)
	const url = "https://example.invalid/cmj/cardout"
	uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"`+url+`"}`, 201)
	uitest.OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"kept"}`, 201)
	e.Rd.SetErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	if r := uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/refresh", "", 200); r.ReadStatus != core.ReadUnreadable {
		t.Fatalf("refresh = %+v, want unreadable", r)
	}
	path := "/api/v1/repos/" + apptest.RepoA
	rename := func(body string) core.Repo {
		t.Helper()
		rec := e.DoOrigin(t, "PATCH", path, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH %s = %d %s", body, rec.Code, rec.Body.String())
		}
		var r core.Repo
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	// A script or agent without an Origin is not a person on the board.
	if msg := uitest.AssertError(t, e.Do(t, "PATCH", path, `{"name":"x"}`), "forbidden"); !strings.Contains(msg, "board") {
		t.Errorf("forbidden message = %q", msg)
	}

	before := len(e.Rd.Probed())
	if r := rename(`{"name":" Board name "}`); r.Hash != apptest.RepoA || r.Name != "Board name" || r.ReadStatus != core.ReadUnreadable {
		t.Fatalf("rename an unreadable repo = %+v", r)
	}
	if n := len(e.Rd.Probed()); n != before {
		t.Errorf("rename probed %d times", n-before)
	}
	if c := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/CO-"+apptest.RepoA+"-1", "", 200); c.Subject != "kept" {
		t.Errorf("card after rename = %+v", c)
	}
	if r := rename(`{"name":""}`); r.Name != "cmj/cardout" {
		t.Fatalf("blank name = %q, want cmj/cardout", r.Name)
	}
	uitest.AssertError(t, e.DoOrigin(t, "PATCH", path, `{"name":"`+strings.Repeat("x", core.MaxRepoName+1)+`"}`), "invalid")
	if repos := uitest.OK[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200); len(repos) != 1 || repos[0].Name != "cmj/cardout" {
		t.Fatalf("repos after a refused name = %+v", repos)
	}
}

func TestRenameRepoSignedIn(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	if _, err := e.St.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/cmj/a"}); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/repos/" + apptest.RepoA
	body := `{"name":"renamed"}`
	if rec := e.Do(t, uitest.Req{Method: "PATCH", Path: path, Body: body, Origin: uitest.Canonical}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("rename signed out = %d, want 401", rec.Code)
	}
	if rec := e.Do(t, uitest.Req{Method: "PATCH", Path: path, Body: body}); rec.Code != http.StatusConflict {
		t.Fatalf("rename without Origin = %d %s, want 409 forbidden", rec.Code, rec.Body.String())
	}
	s := e.SignIn(t)
	rec := e.Do(t, uitest.Req{Method: "PATCH", Path: path, Body: body, Origin: uitest.Canonical, Cookies: []*http.Cookie{s}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"renamed"`) {
		t.Fatalf("rename signed in = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

func TestRenameRepoService(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)
	path := "/api/v1/repos/" + e.Repo
	body := `{"name":"renamed"}`
	for _, cl := range []uitest.SvcClient{
		{Name: "bearer", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Authorization": "Bearer " + uitest.SvcToken, "Origin": uitest.SvcPublic}},
		{Name: "session-as-bearer", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Authorization": "Bearer " + e.Owner.Value, "Origin": uitest.SvcPublic}},
		{Name: "none", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Origin": uitest.SvcPublic}},
	} {
		rec := e.Do(t, h, cl, "PATCH", path, body)
		if want := map[string]int{"bearer": 409, "session-as-bearer": 401, "none": 401}[cl.Name]; rec.Code != want {
			t.Errorf("%s rename = %d %s, want %d", cl.Name, rec.Code, rec.Body.String(), want)
		}
	}
	if r, err := store.FindRepo(context.Background(), e.St, e.Repo); err != nil || r.Name != "cmj/cardout" {
		t.Fatalf("a refused rename changed the repo: %+v, %v", r, err)
	}
	session := uitest.SvcClient{Name: "session", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Origin": uitest.SvcPublic}, Cookie: e.Owner}
	if rec := e.Do(t, h, session, "PATCH", path, body); rec.Code != http.StatusOK {
		t.Fatalf("session rename = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if r, _ := store.FindRepo(context.Background(), e.St, e.Repo); r.Name != "renamed" {
		t.Fatalf("name after rename = %q", r.Name)
	}
}
