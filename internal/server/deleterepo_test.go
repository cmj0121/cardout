package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

// doOrigin sends a request as the board's browser does, with an Origin header.
func (e *apiEnv) doOrigin(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func TestDeleteRepoLocal(t *testing.T) {
	e := newAPI(t)
	ok[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/a"}`, 201)
	ok[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/b"}`, 201)
	ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"gone"}`, 201)

	// A script or agent without an Origin is not a person on the board.
	if msg := assertError(t, e.do(t, "DELETE", "/api/v1/repos/"+apptest.RepoA, ""), "forbidden"); !strings.Contains(msg, "board") {
		t.Errorf("forbidden message = %q", msg)
	}
	if rec := e.doOrigin(t, "DELETE", "/api/v1/repos/"+apptest.RepoA, ""); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete = %d %s, want 204", rec.Code, rec.Body.String())
	}
	repos := ok[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200)
	if len(repos) != 1 || repos[0].Hash != apptest.RepoB {
		t.Fatalf("repos after delete = %+v", repos)
	}
	assertError(t, e.do(t, "GET", "/api/v1/cards/CO-"+apptest.RepoA+"-1", ""), "not_found")
	assertError(t, e.doOrigin(t, "DELETE", "/api/v1/repos/"+apptest.RepoA, ""), "not_found")
}

func TestDeleteRepoSignedIn(t *testing.T) {
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
	if _, err := e.st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/cmj/a"}); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/repos/" + apptest.RepoA
	if rec := e.do(t, req{method: "DELETE", path: path, origin: canonical}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("delete from the board signed out = %d, want 401", rec.Code)
	}
	if rec := e.do(t, req{method: "DELETE", path: path}); rec.Code != http.StatusConflict {
		t.Fatalf("delete without Origin = %d %s, want 409 forbidden", rec.Code, rec.Body.String())
	}
	s := e.signIn(t)
	if rec := e.do(t, req{method: "DELETE", path: path, origin: canonical, cookies: []*http.Cookie{s}}); rec.Code != http.StatusNoContent {
		t.Fatalf("delete signed in = %d %s, want 204", rec.Code, rec.Body.String())
	}
}

func TestDeleteRepoService(t *testing.T) {
	e := newSvcEnv(t)
	h := e.wrapped(t, e.listen)
	path := "/api/v1/repos/" + e.repo
	for _, cl := range []svcClient{
		{name: "bearer", remote: svcRemote, host: svcHost, header: map[string]string{"Authorization": "Bearer " + svcToken, "Origin": svcPublic}},
		{name: "session-as-bearer", remote: svcRemote, host: svcHost, header: map[string]string{"Authorization": "Bearer " + e.owner.Value, "Origin": svcPublic}},
		{name: "none", remote: svcRemote, host: svcHost, header: map[string]string{"Origin": svcPublic}},
	} {
		rec := e.do(t, h, cl, "DELETE", path, "")
		if want := map[string]int{"bearer": 409, "session-as-bearer": 401, "none": 401}[cl.name]; rec.Code != want {
			t.Errorf("%s delete = %d %s, want %d", cl.name, rec.Code, rec.Body.String(), want)
		}
	}
	if _, err := store.FindRepo(context.Background(), e.st, e.repo); err != nil {
		t.Fatalf("a refused delete removed the repo: %v", err)
	}
	session := svcClient{name: "session", remote: svcRemote, host: svcHost, header: map[string]string{"Origin": svcPublic}, cookie: e.owner}
	if rec := e.do(t, h, session, "DELETE", path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("session delete = %d %s, want 204", rec.Code, rec.Body.String())
	}
	if _, err := store.FindRepo(context.Background(), e.st, e.repo); core.CodeOf(err) != core.NotFound {
		t.Fatalf("repo after delete: %v", err)
	}
}

// deletingReader deletes the repository the first time it is probed, as a person on the board
// might while the merge check reads it.
type deletingReader struct {
	*apptest.Reader
	del func()
}

func (d *deletingReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	if d.del != nil {
		d.del()
		d.del = nil
	}
	return d.Reader.Probe(ctx, src)
}

func TestMergeCheckRepoDeletedMidCheck(t *testing.T) {
	e := newMCEnv(t, "")
	var logs strings.Builder
	e.mc.logger = zerolog.New(&logs)
	e.mc.rd = &deletingReader{Reader: e.rd, del: func() {
		if err := e.st.DeleteRepo(e.ctx, apptest.RepoA, core.Actor{Kind: "human", Name: "local"}); err != nil {
			t.Errorf("DeleteRepo: %v", err)
		}
	}}
	if _, err := e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "task", Subject: "open"}, apptest.Worker); err != nil {
		t.Fatal(err)
	}
	e.mc.checkAll(e.ctx)
	if n := len(e.rd.Probed()); n != 1 {
		t.Fatalf("probes = %d, want 1", n)
	}
	if s := logs.String(); strings.Contains(s, `"level":"error"`) {
		t.Fatalf("a repo deleted mid-check logged an error: %s", s)
	}
	e.mc.checkAll(e.ctx)
	if n := len(e.rd.Probed()); n != 1 {
		t.Fatalf("the deleted repo was checked again: %d probes", n)
	}
}
