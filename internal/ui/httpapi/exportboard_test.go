package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// exported decodes a successful export answer as a board file, which refuses unknown fields.
func exported(t *testing.T, rec *httptest.ResponseRecorder, slug string) core.BoardFile {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("export %s = %d %s", slug, rec.Code, rec.Body)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="cardout-`+slug+"-") || !strings.HasSuffix(cd, `.json"`) {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q", ct)
	}
	b, err := core.ReadBoard(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("export %s: %v", slug, err)
	}
	if b.Format != core.BoardFormat || b.Version != core.BoardVersion {
		t.Fatalf("export %s = %s v%d", slug, b.Format, b.Version)
	}
	return b
}

// noSecretKeys fails when the file, a repository or a card has a field naming a token, session,
// secret, member, grant or installation.
func noSecretKeys(t *testing.T, body []byte) {
	t.Helper()
	var file map[string]any
	if err := json.Unmarshal(body, &file); err != nil {
		t.Fatal(err)
	}
	objects := []map[string]any{file}
	for _, r := range file["repositories"].([]any) {
		repo := r.(map[string]any)
		objects = append(objects, repo)
		for _, c := range repo["cards"].([]any) {
			objects = append(objects, c.(map[string]any))
		}
	}
	for _, o := range objects {
		for k := range o {
			for _, bad := range []string{"token", "session", "secret", "member", "grant", "installation"} {
				if strings.Contains(strings.ToLower(k), bad) {
					t.Fatalf("export has field %q", k)
				}
			}
		}
	}
}

// TestExportAPI: an owner or admin downloads their workspace's board file, holding its own
// repositories and cards alone and no secret, and each download is in its audit log; a member,
// a viewer, an agent token, the signed out and other workspaces' people are refused.
func TestExportAPI(t *testing.T) {
	e := uitest.NewTok(t)
	ctx := context.Background()
	_, value := e.Mint(t, e.Hubot, "/api/v1/w/acme/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	acme, err := e.St.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	inAcme, err := e.St.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/acme", Workspace: acme})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.St.AddMember(ctx, acme, core.RoleOwner, core.Member{UserID: uitest.GhID("monalisa"), Login: "monalisa", Role: core.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	session, err := e.St.SignIn(ctx, core.GitHubAccount{UserID: uitest.GhID("monalisa"), Login: "monalisa", Name: "monalisa", Token: "gho_monalisa"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	monalisa := &http.Cookie{Name: auth.SessionCookie, Value: session}

	// the default workspace's owner: its two repositories and their cards, no secret
	rec := e.Board(t, e.Owner, "GET", "/api/v1/export", "")
	file := exported(t, rec, "default")
	if len(file.Repositories) != 2 || file.Repositories[0].Workspace != "" || len(file.Repositories[0].Cards)+len(file.Repositories[1].Cards) != 2 {
		t.Fatalf("default export = %+v", file.Repositories)
	}
	for _, secret := range []string{value, "gho_", e.Owner.Value, e.Hubot.Value, session} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("export holds secret %q", secret)
		}
	}
	noSecretKeys(t, rec.Body.Bytes())
	exported(t, e.Board(t, e.Owner, "GET", "/api/v1/w/default/export", ""), "default")

	// acme's owner and admin: acme's repository alone
	for _, who := range []*http.Cookie{e.Hubot, monalisa} {
		rec := e.Board(t, who, "GET", "/api/v1/w/acme/export", "")
		file := exported(t, rec, "acme")
		if len(file.Repositories) != 1 || file.Repositories[0].Hash != inAcme.Hash || file.Repositories[0].Workspace != "acme" {
			t.Fatalf("acme export = %+v", file.Repositories)
		}
		noSecretKeys(t, rec.Body.Bytes())
	}

	// refused: a member, an agent token, someone outside the workspace, the signed out, a viewer
	uitest.WantError(t, e.Board(t, e.Hubot, "GET", "/api/v1/export", ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, value, "GET", "/api/v1/w/acme/export", ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Board(t, e.Owner, "GET", "/api/v1/w/acme/export", ""), http.StatusNotFound, "not_found")
	if rec := e.Board(t, nil, "GET", "/api/v1/w/acme/export", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed out = %d %s", rec.Code, rec.Body)
	}
	hubot := strconv.FormatInt(uitest.GhID("hubot"), 10)
	if rec := e.Board(t, e.Owner, "PATCH", "/api/v1/members/"+hubot, `{"role":"viewer"}`); rec.Code != http.StatusOK {
		t.Fatalf("set role = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, e.Board(t, e.Hubot, "GET", "/api/v1/export", ""), http.StatusConflict, "forbidden")

	// each download, and only those, is in its own workspace's audit log
	count := func(id int64) (rows []core.AuditEntry) {
		page, err := e.St.ListAudit(ctx, id, 0, core.MaxAuditPage)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Entries {
			if row.Action == core.AuditWorkspaceExport {
				rows = append(rows, row)
			}
		}
		return rows
	}
	rows := count(core.DefaultWorkspace)
	if len(rows) != 2 || rows[0].Actor != (core.Actor{Kind: "human", Name: "octocat"}) || !strings.Contains(string(rows[0].Detail), `"cards":2`) ||
		!strings.Contains(string(rows[0].Detail), `"repos":2`) {
		t.Fatalf("default export rows = %+v", rows)
	}
	rows = count(acme)
	if len(rows) != 2 || rows[0].Actor.Name != "monalisa" || rows[1].Actor.Name != "hubot" || string(rows[0].Detail) != `{"cards":0,"repos":1}` {
		t.Fatalf("acme export rows = %+v", rows)
	}
}
