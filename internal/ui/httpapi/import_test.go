package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/ui/httpapi"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// spaces is an endless body of blanks.
type spaces struct{}

func (spaces) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

// upload posts body to path as the browser signed in with cookie; length -1 sends no Content-Length.
func upload(t *testing.T, e *uitest.Tok, cookie *http.Cookie, path string, body io.Reader, length int64) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", path, body)
	req.ContentLength = length
	req.RemoteAddr, req.Host = uitest.SvcRemote, uitest.SvcHost
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", uitest.SvcPublic)
	req.AddCookie(uitest.SecureCookie(cookie))
	rec := httptest.NewRecorder()
	e.H.ServeHTTP(rec, req)
	return rec
}

func preview(t *testing.T, rec *httptest.ResponseRecorder) core.ImportPreview {
	t.Helper()
	var p core.ImportPreview
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &p) != nil {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	return p
}

// TestImportAPI: acme's owner previews and imports another server's board file into acme, the
// file's workspace and an existing hash's owner notwithstanding; a repository another workspace
// holds, a replace without the slug and a body over 50 MiB are refused and recorded; a member, a
// viewer, an agent token, the signed out and another workspace's owner cannot import.
func TestImportAPI(t *testing.T) {
	e := uitest.NewTok(t)
	ctx := context.Background()
	acme, err := e.St.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	rec := e.Board(t, e.Owner, "GET", "/api/v1/export", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export = %d %s", rec.Code, rec.Body)
	}
	here := rec.Body.String()
	// the same board under hashes this server does not hold, as another server exported it, on a
	// host acme may name
	moved := strings.NewReplacer(e.R1, "0000F00D", e.R2, "0000BEEF", "https://example.invalid/", "https://github.com/").Replace(here)
	var probe core.BoardFile
	if err := json.Unmarshal([]byte(moved), &probe); err != nil || probe.Repositories[0].Hash == e.R1 {
		t.Fatalf("moved file = %v", err)
	}
	post := func(cookie *http.Cookie, path, body string) *httptest.ResponseRecorder {
		return e.Board(t, cookie, "POST", path, body)
	}

	p := preview(t, post(e.Hubot, "/api/v1/w/acme/import?dry_run=true", moved))
	if !p.DryRun || len(p.Added) != 2 || p.Repos != 2 || p.Cards != 2 || len(p.Refused) != 0 {
		t.Fatalf("dry run = %+v", p)
	}
	if rec := e.Board(t, e.Hubot, "GET", "/api/v1/w/acme/repos", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("dry run wrote: %d %s", rec.Code, rec.Body)
	}

	p = preview(t, post(e.Hubot, "/api/v1/w/acme/import", moved))
	if p.DryRun || len(p.Added) != 2 {
		t.Fatalf("import = %+v", p)
	}
	rec = e.Board(t, e.Hubot, "GET", "/api/v1/w/acme/repos", "")
	if !strings.Contains(rec.Body.String(), "0000F00D") || !strings.Contains(rec.Body.String(), "0000BEEF") {
		t.Fatalf("acme repos = %s", rec.Body)
	}
	// the file carries no token and acme has no installation: each needs re-linking
	var repos []core.Repo
	if err := json.Unmarshal(rec.Body.Bytes(), &repos); err != nil || len(repos) != 2 || !repos[0].NeedsRelink || !repos[1].NeedsRelink ||
		strings.Count(rec.Body.String(), `"needsRelink":true`) != 2 {
		t.Fatalf("acme repos after the import = %s", rec.Body)
	}

	// refused: already there without a confirmed replace, another workspace's hashes, a bad dry_run
	uitest.WantError(t, post(e.Hubot, "/api/v1/w/acme/import", moved), http.StatusConflict, "conflict")
	uitest.WantError(t, post(e.Hubot, "/api/v1/w/acme/import?on_conflict=replace&confirm=default", moved), http.StatusConflict, "conflict")
	rec = post(e.Hubot, "/api/v1/w/acme/import?on_conflict=replace&confirm=acme", here)
	uitest.WantError(t, rec, http.StatusConflict, "conflict")
	if !strings.Contains(rec.Body.String(), "cannot be imported here") || strings.Contains(rec.Body.String(), "another workspace") ||
		strings.Contains(rec.Body.String(), "default") {
		t.Fatalf("another workspace's hash = %s", rec.Body)
	}
	uitest.WantError(t, post(e.Hubot, "/api/v1/w/acme/import?dry_run=maybe", moved), http.StatusBadRequest, "invalid")
	p = preview(t, post(e.Hubot, "/api/v1/w/acme/import?on_conflict=replace&confirm=acme", moved))
	if len(p.Replaced) != 2 {
		t.Fatalf("replace = %+v", p)
	}

	// over 50 MiB: by its Content-Length, or as it streams in without one
	for _, length := range []int64{httpapi.MaxImportBody + 1, -1} {
		var body io.Reader = strings.NewReader(moved)
		if length == -1 {
			body = io.LimitReader(spaces{}, httpapi.MaxImportBody+1)
		}
		rec := upload(t, e, e.Hubot, "/api/v1/w/acme/import", body, length)
		uitest.WantError(t, rec, http.StatusRequestEntityTooLarge, "too_large")
		if !strings.Contains(rec.Body.String(), "cardout import") {
			t.Fatalf("413 = %s", rec.Body)
		}
	}
	if rec := upload(t, e, e.Hubot, "/api/v1/w/acme/import?dry_run=1", bytes.NewReader([]byte(moved)), int64(len(moved))); rec.Code != http.StatusOK {
		t.Fatalf("a file within the limit = %d %s", rec.Code, rec.Body)
	}

	// an admin imports too
	if _, err := e.St.AddMember(ctx, acme, core.RoleOwner, core.Member{UserID: uitest.GhID("monalisa"), Login: "monalisa", Role: core.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	session, err := e.St.SignIn(ctx, core.GitHubAccount{UserID: uitest.GhID("monalisa"), Login: "monalisa", Name: "monalisa", Token: "gho_monalisa"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	monalisa := &http.Cookie{Name: auth.SessionCookie, Value: session}
	preview(t, post(monalisa, "/api/v1/w/acme/import?dry_run=true", moved))

	// refused before the file is read: a member, an agent token, someone outside, the signed out, a viewer
	_, token := e.Mint(t, e.Hubot, "/api/v1/w/acme/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	uitest.WantError(t, post(e.Hubot, "/api/v1/import", moved), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, token, "POST", "/api/v1/w/acme/import", moved), http.StatusConflict, "forbidden")
	uitest.WantError(t, post(e.Owner, "/api/v1/w/acme/import", moved), http.StatusNotFound, "not_found")
	if rec := post(nil, "/api/v1/w/acme/import", moved); rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed out = %d %s", rec.Code, rec.Body)
	}
	hubot := strconv.FormatInt(uitest.GhID("hubot"), 10)
	if rec := e.Board(t, e.Owner, "PATCH", "/api/v1/members/"+hubot, `{"role":"viewer"}`); rec.Code != http.StatusOK {
		t.Fatalf("set role = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, post(e.Hubot, "/api/v1/import", moved), http.StatusConflict, "forbidden")

	// every import the owner or admin sent, but the dry runs, is in acme's log: two imported,
	// two conflicts, another workspace's hashes, a bad dry_run is not an import, and two too large
	page, err := e.St.ListAudit(ctx, acme, 0, core.MaxAuditPage)
	if err != nil {
		t.Fatal(err)
	}
	var outcomes []string
	for _, row := range page.Entries {
		if row.Action == core.AuditWorkspaceImport {
			var d struct{ Outcome, Reason string }
			if err := json.Unmarshal(row.Detail, &d); err != nil || row.Actor.Name != "hubot" {
				t.Fatalf("row = %+v", row)
			}
			outcomes = append([]string{d.Outcome}, outcomes...)
		}
	}
	if strings.Join(outcomes, ",") != "imported,refused,refused,refused,imported,refused,refused" {
		t.Fatalf("import rows = %v", outcomes)
	}
	page, err = e.St.ListAudit(ctx, core.DefaultWorkspace, 0, core.MaxAuditPage)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range page.Entries {
		if row.Action == core.AuditWorkspaceImport {
			t.Fatalf("default logged %+v", row)
		}
	}
}
