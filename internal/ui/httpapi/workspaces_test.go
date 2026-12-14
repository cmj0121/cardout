package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

type wsEnv struct {
	h     http.Handler
	st    store.Store
	path  string
	rd    *apptest.Reader
	owner *http.Cookie // octocat
	other *http.Cookie // hubot
}

// newWSEnv serves New in local mode with GitHub sign-in, octocat and hubot signed in.
func newWSEnv(t *testing.T, opts ...Option) *wsEnv {
	t.Helper()
	path := t.TempDir() + "/cardout.db"
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := apptest.OpenStoreAt(t, path, sqlstore.WithSecret(box))
	session := func(login string) *http.Cookie {
		v, err := st.SignIn(context.Background(), core.GitHubAccount{UserID: ghID(login), Login: login, Name: login, Token: "gho_" + login}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: sessionCookie, Value: v}
	}
	rd := apptest.NewReader()
	h := New(zerolog.Nop(), nil, st, append([]Option{
		WithReader(rd),
		WithGitHubAPI(fakeGitHubAPI{user: octocat}),
		WithAuth(AuthConfig{
			ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: "http://127.0.0.1:8080/auth/github/callback",
			Endpoint: oauth2.Endpoint{AuthURL: "http://127.0.0.1:1/authorize", TokenURL: "http://127.0.0.1:1/token"},
		}),
	}, opts...)...)
	return &wsEnv{h: h, st: st, path: path, rd: rd, owner: session("octocat"), other: session("hubot")}
}

// as sends a request from a browser signed in with cookie; nil sends one without Origin or cookie.
func (e *wsEnv) as(t *testing.T, cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// exec runs SQL on the store's database: SQLite creates no workspace of its own.
func (e *wsEnv) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", e.path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// addWorkspace adds workspace slug with login as role, as PostgreSQL's CreateWorkspace would.
func (e *wsEnv) addWorkspace(t *testing.T, slug string, members map[string]string) {
	t.Helper()
	e.exec(t, "INSERT INTO workspaces (slug, name, plan, created_at) VALUES (?, ?, 'unlimited', '2026-12-01T00:00:00.000Z')", slug, strings.ToUpper(slug))
	for login, role := range members {
		e.exec(t, "INSERT INTO members (workspace_id, user_id, login, role) SELECT id, ?, ?, ? FROM workspaces WHERE slug = ?", ghID(login), login, role, slug)
	}
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body struct {
		Error struct{ Code, Message string }
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != status || body.Error.Code != code {
		t.Fatalf("status %d %s, want %d %s: %s", rec.Code, body.Error.Code, status, code, rec.Body)
	}
}

func listed(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var list []core.Workspace
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, w := range list {
		out = append(out, w.Slug+":"+w.Role)
	}
	return out
}

func TestWorkspacesList(t *testing.T) {
	e := newWSEnv(t)
	if got := listed(t, e.as(t, nil, "GET", "/api/v1/workspaces", "")); strings.Join(got, " ") != "default:owner" {
		t.Fatalf("default only = %v", got)
	}
	e.addWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "viewer"})
	e.addWorkspace(t, "beta", map[string]string{"hubot": "admin"})
	if got := listed(t, e.as(t, e.owner, "GET", "/api/v1/workspaces", "")); strings.Join(got, " ") != "default:owner acme:owner" {
		t.Fatalf("octocat = %v", got)
	}
	if got := listed(t, e.as(t, e.other, "GET", "/api/v1/workspaces", "")); strings.Join(got, " ") != "default:owner acme:viewer beta:admin" {
		t.Fatalf("hubot = %v", got)
	}
}

func TestWorkspaceCreate(t *testing.T) {
	e := newWSEnv(t)
	wantError(t, e.as(t, nil, "POST", "/api/v1/workspaces", `{"slug":"acme"}`), http.StatusConflict, "forbidden")
	wantError(t, e.as(t, e.owner, "POST", "/api/v1/workspaces", `{"slug":"Acme!"}`), http.StatusBadRequest, "invalid")
	wantError(t, e.as(t, e.owner, "POST", "/api/v1/workspaces", `{"slug":"acme","plan":"pro"}`), http.StatusBadRequest, "invalid")
	rec := e.as(t, e.owner, "POST", "/api/v1/workspaces", `{"slug":"acme","name":"Acme"}`)
	wantError(t, rec, http.StatusConflict, "conflict")
	if !strings.Contains(rec.Body.String(), "PostgreSQL") {
		t.Fatalf("SQLite refusal = %s", rec.Body)
	}

	off := newWSEnv(t, WithWorkspaces(0))
	wantError(t, off.as(t, off.owner, "POST", "/api/v1/workspaces", `{"slug":"acme"}`), http.StatusConflict, "quota_exceeded")
	neg := newWSEnv(t, WithWorkspaces(-2))
	wantError(t, neg.as(t, neg.owner, "POST", "/api/v1/workspaces", `{"slug":"acme"}`), http.StatusConflict, "quota_exceeded")
}

func TestWorkspaceDelete(t *testing.T) {
	e := newWSEnv(t)
	e.addWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "admin"})
	e.addWorkspace(t, "beta", map[string]string{"octocat": "owner"})
	const url = "https://github.com/cmj/cardout"
	for _, ws := range []string{"acme", "beta", ""} {
		rec := e.as(t, e.owner, "POST", "/api/v1/repos", `{"url":"`+url+`","workspace":"`+ws+`"}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create in %q: %d %s", ws, rec.Code, rec.Body)
		}
	}
	// each workspace lists its own repos; a deleted one is not found
	repos := func() []string {
		var out []string
		for _, base := range []string{"/api/v1/w/acme", "/api/v1/w/beta", "/api/v1"} {
			rec := e.as(t, e.owner, "GET", base+"/repos", "")
			if rec.Code == http.StatusNotFound {
				continue
			}
			var list []core.Repo
			if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
				t.Fatal(err)
			}
			for _, r := range list {
				out = append(out, r.Workspace)
			}
		}
		return out
	}
	if got := strings.Join(repos(), ","); got != "acme,beta," {
		t.Fatalf("repo workspaces = %q", got)
	}

	wantError(t, e.as(t, nil, "DELETE", "/api/v1/w/acme?confirm=acme", ""), http.StatusConflict, "forbidden")
	wantError(t, e.as(t, e.other, "DELETE", "/api/v1/w/beta?confirm=beta", ""), http.StatusNotFound, "not_found")
	wantError(t, e.as(t, e.other, "DELETE", "/api/v1/w/acme?confirm=acme", ""), http.StatusConflict, "forbidden")
	wantError(t, e.as(t, e.owner, "DELETE", "/api/v1/w/acme", ""), http.StatusBadRequest, "invalid")
	wantError(t, e.as(t, e.owner, "DELETE", "/api/v1/w/acme", `{"confirm":"beta"}`), http.StatusBadRequest, "invalid")
	wantError(t, e.as(t, e.owner, "DELETE", "/api/v1/w/default?confirm=default", ""), http.StatusConflict, "conflict")
	if rec := e.as(t, e.owner, "DELETE", "/api/v1/w/acme", `{"confirm":"acme"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(repos(), ","); got != "beta," {
		t.Fatalf("repo workspaces after delete = %q", got)
	}
	if got := listed(t, e.as(t, e.owner, "GET", "/api/v1/workspaces", "")); strings.Join(got, " ") != "default:owner beta:owner" {
		t.Fatalf("after delete = %v", got)
	}
}

// TestRepoInWorkspace: registering a repo checks the workspace and, once workspaces are
// shared, the git host before anything reads the URL.
func TestRepoInWorkspace(t *testing.T) {
	e := newWSEnv(t)
	if rec := e.as(t, e.owner, "POST", "/api/v1/repos", `{"url":"https://git.example.invalid/o/legacy"}`); rec.Code != http.StatusCreated {
		t.Fatalf("default alone keeps any host: %d %s", rec.Code, rec.Body)
	}
	e.addWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "member"})
	probes := len(e.rd.Probes)
	for _, ws := range []string{"", "default", "acme"} {
		rec := e.as(t, e.owner, "POST", "/api/v1/repos", `{"url":"https://10.0.0.8/o/r","workspace":"`+ws+`"}`)
		wantError(t, rec, http.StatusBadRequest, "invalid")
		if !strings.Contains(rec.Body.String(), "github.com") {
			t.Fatalf("refusal = %s", rec.Body)
		}
	}
	if len(e.rd.Probes) != probes {
		t.Fatal("a refused host was probed")
	}
	wantError(t, e.as(t, e.owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/r","workspace":"nope"}`), http.StatusNotFound, "not_found")
	wantError(t, e.as(t, e.other, "POST", "/api/v1/repos", `{"url":"https://github.com/o/r","workspace":"acme"}`), http.StatusConflict, "forbidden")

	rec := e.as(t, e.owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/r","workspace":"acme"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.as(t, e.owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/r","workspace":"acme"}`), http.StatusConflict, "conflict")
	if rec := e.as(t, e.owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/r"}`); rec.Code != http.StatusCreated {
		t.Fatalf("same URL in the default workspace: %d %s", rec.Code, rec.Body)
	}

	e.exec(t, "INSERT INTO repos (hash, workspace_id, name) SELECT '0000000E', id, 'legacy' FROM workspaces WHERE slug = 'acme'")
	wantError(t, e.as(t, e.owner, "PATCH", "/api/v1/repos/0000000E", `{"url":"https://github.com/o/legacy"}`), http.StatusNotFound, "not_found")
	wantError(t, e.as(t, e.owner, "PATCH", "/api/v1/w/acme/repos/0000000E", `{"url":"https://169.254.169.254/o/r"}`), http.StatusBadRequest, "invalid")
	if rec := e.as(t, e.owner, "PATCH", "/api/v1/w/acme/repos/0000000E", `{"url":"https://github.com/o/legacy"}`); rec.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body)
	}
}
