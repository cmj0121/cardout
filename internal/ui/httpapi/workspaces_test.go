package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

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
	e := uitest.NewWS(t)
	if got := listed(t, e.As(t, nil, "GET", "/api/v1/workspaces", "")); strings.Join(got, " ") != "default:owner" {
		t.Fatalf("default only = %v", got)
	}
	e.AddWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "viewer"})
	e.AddWorkspace(t, "beta", map[string]string{"hubot": "admin"})
	if got := listed(t, e.As(t, e.Owner, "GET", "/api/v1/workspaces", "")); strings.Join(got, " ") != "default:owner acme:owner" {
		t.Fatalf("octocat = %v", got)
	}
	if got := listed(t, e.As(t, e.Other, "GET", "/api/v1/workspaces", "")); strings.Join(got, " ") != "default:owner acme:viewer beta:admin" {
		t.Fatalf("hubot = %v", got)
	}
}

func TestWorkspaceCreate(t *testing.T) {
	e := uitest.NewWS(t)
	uitest.WantError(t, e.As(t, nil, "POST", "/api/v1/workspaces", `{"slug":"acme"}`), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.As(t, e.Owner, "POST", "/api/v1/workspaces", `{"slug":"Acme!"}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, e.As(t, e.Owner, "POST", "/api/v1/workspaces", `{"slug":"acme","plan":"pro"}`), http.StatusBadRequest, "invalid")
	rec := e.As(t, e.Owner, "POST", "/api/v1/workspaces", `{"slug":"acme","name":"Acme"}`)
	uitest.WantError(t, rec, http.StatusConflict, "conflict")
	if !strings.Contains(rec.Body.String(), "PostgreSQL") {
		t.Fatalf("SQLite refusal = %s", rec.Body)
	}

	off := uitest.NewWS(t, server.WithWorkspaces(0))
	uitest.WantError(t, off.As(t, off.Owner, "POST", "/api/v1/workspaces", `{"slug":"acme"}`), http.StatusConflict, "quota_exceeded")
	neg := uitest.NewWS(t, server.WithWorkspaces(-2))
	uitest.WantError(t, neg.As(t, neg.Owner, "POST", "/api/v1/workspaces", `{"slug":"acme"}`), http.StatusConflict, "quota_exceeded")
}

// TestWorkspaceCreateClosed: a service-mode server that turns creating workspaces off lets nobody,
// but the logins CARDOUT_ADMINS lists: one of them, a member of nothing, gets past the quota (to
// SQLite's own refusal), while a member, and the owner when not listed, do not; with no login
// listed nobody does, the owner included.
func TestWorkspaceCreateClosed(t *testing.T) {
	create := func(e *uitest.Auth, login, ownerEmail string) *httptest.ResponseRecorder {
		s := uitest.SecureCookie(uitest.Session(t, e.St, login, ownerEmail))
		return e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/workspaces", Body: `{"slug":"acme"}`, Origin: uitest.SvcPublic, Cookies: []*http.Cookie{s}})
	}
	off := "creating workspaces is turned off on this server"

	e := uitest.NewServiceAuth(t, memberAPI, server.WithWorkspaces(0), server.WithAdmins(uitest.Admins(t, memberAPI, "monalisa")))
	uitest.AddWorkspace(t, e.DBPath, "team", map[string]string{"hubot": "owner"})
	rec := create(e, "monalisa", "")
	uitest.WantError(t, rec, http.StatusConflict, "conflict")
	if !strings.Contains(rec.Body.String(), "PostgreSQL") {
		t.Errorf("a listed admin = %s, want SQLite's refusal past the quota", rec.Body)
	}
	for _, who := range [][2]string{{"hubot", ""}, {"octocat", uitest.SvcOwner}} {
		rec := create(e, who[0], who[1])
		uitest.WantError(t, rec, http.StatusConflict, "quota_exceeded")
		if !strings.Contains(rec.Body.String(), off) {
			t.Errorf("%s = %s, want %q", who[0], rec.Body, off)
		}
	}

	none := uitest.NewServiceAuth(t, memberAPI, server.WithWorkspaces(0))
	rec = create(none, "octocat", uitest.SvcOwner)
	uitest.WantError(t, rec, http.StatusConflict, "quota_exceeded")
	if !strings.Contains(rec.Body.String(), off) {
		t.Errorf("the owner with no admin listed = %s, want %q", rec.Body, off)
	}

	// with a limit it follows the quota for an admin as for anyone: here SQLite's refusal, for both
	open := uitest.NewServiceAuth(t, memberAPI, server.WithWorkspaces(3), server.WithAdmins(uitest.Admins(t, memberAPI, "monalisa")))
	uitest.AddWorkspace(t, open.DBPath, "team", map[string]string{"hubot": "owner"})
	for _, login := range []string{"monalisa", "hubot"} {
		uitest.WantError(t, create(open, login, ""), http.StatusConflict, "conflict")
	}
}

func TestWorkspaceDelete(t *testing.T) {
	e := uitest.NewWS(t)
	e.AddWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "admin"})
	e.AddWorkspace(t, "beta", map[string]string{"octocat": "owner"})
	const url = "https://github.com/cmj/cardout"
	for _, ws := range []string{"acme", "beta", ""} {
		rec := e.As(t, e.Owner, "POST", "/api/v1/repos", `{"url":"`+url+`","workspace":"`+ws+`"}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create in %q: %d %s", ws, rec.Code, rec.Body)
		}
	}
	// each workspace lists its own repos; a deleted one is not found
	repos := func() []string {
		var out []string
		for _, base := range []string{"/api/v1/w/acme", "/api/v1/w/beta", "/api/v1"} {
			rec := e.As(t, e.Owner, "GET", base+"/repos", "")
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

	uitest.WantError(t, e.As(t, nil, "DELETE", "/api/v1/w/acme?confirm=acme", ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.As(t, e.Other, "DELETE", "/api/v1/w/beta?confirm=beta", ""), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.As(t, e.Other, "DELETE", "/api/v1/w/acme?confirm=acme", ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.As(t, e.Owner, "DELETE", "/api/v1/w/acme", ""), http.StatusBadRequest, "invalid")
	uitest.WantError(t, e.As(t, e.Owner, "DELETE", "/api/v1/w/acme", `{"confirm":"beta"}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, e.As(t, e.Owner, "DELETE", "/api/v1/w/default?confirm=default", ""), http.StatusConflict, "conflict")
	if rec := e.As(t, e.Owner, "DELETE", "/api/v1/w/acme", `{"confirm":"acme"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(repos(), ","); got != "beta," {
		t.Fatalf("repo workspaces after delete = %q", got)
	}
	if got := listed(t, e.As(t, e.Owner, "GET", "/api/v1/workspaces", "")); strings.Join(got, " ") != "default:owner beta:owner" {
		t.Fatalf("after delete = %v", got)
	}
}

// TestRepoInWorkspace: registering a repo checks the workspace and, once workspaces are
// shared, the git host before anything reads the URL.
func TestRepoInWorkspace(t *testing.T) {
	e := uitest.NewWS(t)
	if rec := e.As(t, e.Owner, "POST", "/api/v1/repos", `{"url":"https://git.example.invalid/o/legacy"}`); rec.Code != http.StatusCreated {
		t.Fatalf("default alone keeps any host: %d %s", rec.Code, rec.Body)
	}
	e.AddWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "member"})
	probes := len(e.Rd.Probes)
	for _, ws := range []string{"", "default", "acme"} {
		rec := e.As(t, e.Owner, "POST", "/api/v1/repos", `{"url":"https://10.0.0.8/o/r","workspace":"`+ws+`"}`)
		uitest.WantError(t, rec, http.StatusBadRequest, "invalid")
		if !strings.Contains(rec.Body.String(), "github.com") {
			t.Fatalf("refusal = %s", rec.Body)
		}
	}
	if len(e.Rd.Probes) != probes {
		t.Fatal("a refused host was probed")
	}
	uitest.WantError(t, e.As(t, e.Owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/r","workspace":"nope"}`), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.As(t, e.Other, "POST", "/api/v1/repos", `{"url":"https://github.com/o/r","workspace":"acme"}`), http.StatusConflict, "forbidden")

	rec := e.As(t, e.Owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/r","workspace":"acme"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, e.As(t, e.Owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/r","workspace":"acme"}`), http.StatusConflict, "conflict")
	if rec := e.As(t, e.Owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/r"}`); rec.Code != http.StatusCreated {
		t.Fatalf("same URL in the default workspace: %d %s", rec.Code, rec.Body)
	}

	apptest.ExecAt(t, e.Path, "INSERT INTO repos (hash, workspace_id, name) SELECT '0000000E', id, 'legacy' FROM workspaces WHERE slug = 'acme'")
	uitest.WantError(t, e.As(t, e.Owner, "PATCH", "/api/v1/repos/0000000E", `{"url":"https://github.com/o/legacy"}`), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.As(t, e.Owner, "PATCH", "/api/v1/w/acme/repos/0000000E", `{"url":"https://169.254.169.254/o/r"}`), http.StatusBadRequest, "invalid")
	if rec := e.As(t, e.Owner, "PATCH", "/api/v1/w/acme/repos/0000000E", `{"url":"https://github.com/o/legacy"}`); rec.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body)
	}
}
