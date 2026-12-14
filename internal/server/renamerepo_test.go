package server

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
)

func TestRenameRepoLocal(t *testing.T) {
	e := newAPI(t)
	const url = "https://example.invalid/cmj/cardout"
	ok[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"`+url+`"}`, 201)
	ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"kept"}`, 201)
	e.rd.SetErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	if r := ok[core.Repo](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/refresh", "", 200); r.ReadStatus != core.ReadUnreadable {
		t.Fatalf("refresh = %+v, want unreadable", r)
	}
	path := "/api/v1/repos/" + apptest.RepoA
	rename := func(body string) core.Repo {
		t.Helper()
		rec := e.doOrigin(t, "PATCH", path, body)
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
	if msg := assertError(t, e.do(t, "PATCH", path, `{"name":"x"}`), "forbidden"); !strings.Contains(msg, "board") {
		t.Errorf("forbidden message = %q", msg)
	}

	before := len(e.rd.Probed())
	if r := rename(`{"name":" Board name "}`); r.Hash != apptest.RepoA || r.Name != "Board name" || r.ReadStatus != core.ReadUnreadable {
		t.Fatalf("rename an unreadable repo = %+v", r)
	}
	if n := len(e.rd.Probed()); n != before {
		t.Errorf("rename probed %d times", n-before)
	}
	if c := ok[core.Card](t, e, "GET", "/api/v1/cards/CO-"+apptest.RepoA+"-1", "", 200); c.Subject != "kept" {
		t.Errorf("card after rename = %+v", c)
	}
	if r := rename(`{"name":""}`); r.Name != "cmj/cardout" {
		t.Fatalf("blank name = %q, want cmj/cardout", r.Name)
	}
	assertError(t, e.doOrigin(t, "PATCH", path, `{"name":"`+strings.Repeat("x", core.MaxRepoName+1)+`"}`), "invalid")
	if repos := ok[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200); len(repos) != 1 || repos[0].Name != "cmj/cardout" {
		t.Fatalf("repos after a refused name = %+v", repos)
	}
}

func TestRenameRepoSignedIn(t *testing.T) {
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
	if _, err := e.st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/cmj/a"}); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/repos/" + apptest.RepoA
	body := `{"name":"renamed"}`
	if rec := e.do(t, req{method: "PATCH", path: path, body: body, origin: canonical}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("rename signed out = %d, want 401", rec.Code)
	}
	if rec := e.do(t, req{method: "PATCH", path: path, body: body}); rec.Code != http.StatusConflict {
		t.Fatalf("rename without Origin = %d %s, want 409 forbidden", rec.Code, rec.Body.String())
	}
	s := e.signIn(t)
	rec := e.do(t, req{method: "PATCH", path: path, body: body, origin: canonical, cookies: []*http.Cookie{s}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"renamed"`) {
		t.Fatalf("rename signed in = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

func TestRenameRepoService(t *testing.T) {
	e := newSvcEnv(t)
	h := e.wrapped(t, e.listen)
	path := "/api/v1/repos/" + e.repo
	body := `{"name":"renamed"}`
	for _, cl := range []svcClient{
		{name: "bearer", remote: svcRemote, host: svcHost, header: map[string]string{"Authorization": "Bearer " + svcToken, "Origin": svcPublic}},
		{name: "session-as-bearer", remote: svcRemote, host: svcHost, header: map[string]string{"Authorization": "Bearer " + e.owner.Value, "Origin": svcPublic}},
		{name: "none", remote: svcRemote, host: svcHost, header: map[string]string{"Origin": svcPublic}},
	} {
		rec := e.do(t, h, cl, "PATCH", path, body)
		if want := map[string]int{"bearer": 409, "session-as-bearer": 401, "none": 401}[cl.name]; rec.Code != want {
			t.Errorf("%s rename = %d %s, want %d", cl.name, rec.Code, rec.Body.String(), want)
		}
	}
	if r, err := store.FindRepo(context.Background(), e.st, e.repo); err != nil || r.Name != "cmj/cardout" {
		t.Fatalf("a refused rename changed the repo: %+v, %v", r, err)
	}
	session := svcClient{name: "session", remote: svcRemote, host: svcHost, header: map[string]string{"Origin": svcPublic}, cookie: e.owner}
	if rec := e.do(t, h, session, "PATCH", path, body); rec.Code != http.StatusOK {
		t.Fatalf("session rename = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if r, _ := store.FindRepo(context.Background(), e.st, e.repo); r.Name != "renamed" {
		t.Fatalf("name after rename = %q", r.Name)
	}
}
