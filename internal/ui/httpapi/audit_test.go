package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// auditPageOf decodes an audit log page answer.
func auditPageOf(t *testing.T, rec *httptest.ResponseRecorder) core.AuditPage {
	t.Helper()
	var page core.AuditPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("audit page %d %s: %v", rec.Code, rec.Body, err)
	}
	return page
}

// TestAuditAPI: owners and admins read their workspace's audit log, newest first, a page at a
// time; other roles and agent tokens are refused; the server-wide rows are a CardOut admin's.
func TestAuditAPI(t *testing.T) {
	e := uitest.NewTok(t)
	tok, value := e.Mint(t, e.Hubot, "/api/v1/w/acme/tokens", `{"name":"ci","access":"write","allRepos":true}`)
	hubot := strconv.FormatInt(uitest.GhID("hubot"), 10)
	if rec := e.Board(t, e.Owner, "PATCH", "/api/v1/members/"+hubot, `{"role":"viewer"}`); rec.Code != http.StatusOK {
		t.Fatalf("set role = %d %s", rec.Code, rec.Body)
	}

	rec := e.Board(t, e.Owner, "GET", "/api/v1/audit?limit=1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("owner audit = %d %s", rec.Code, rec.Body)
	}
	page := auditPageOf(t, rec)
	if len(page.Entries) != 1 || page.Next == nil {
		t.Fatalf("first page = %+v", page)
	}
	last := page.Entries[0]
	if last.Action != core.AuditMemberRole || last.Actor != (core.Actor{Kind: "human", Name: "octocat"}) || !strings.Contains(string(last.Detail), `"role":"viewer"`) {
		t.Fatalf("newest row = %+v %s", last, last.Detail)
	}
	rec = e.Board(t, e.Owner, "GET", "/api/v1/audit?limit=1&before="+strconv.FormatInt(*page.Next, 10), "")
	if next := auditPageOf(t, rec); len(next.Entries) != 1 || next.Entries[0].Seq >= last.Seq {
		t.Fatalf("second page = %+v", next)
	}
	for _, q := range []string{"?limit=0", "?limit=999", "?before=x", "?before=-1"} {
		uitest.WantError(t, e.Board(t, e.Owner, "GET", "/api/v1/audit"+q, ""), http.StatusBadRequest, "invalid")
	}

	// hubot owns acme: the token they made is there, under their name, without its value
	rec = e.Board(t, e.Hubot, "GET", "/api/v1/w/acme/audit", "")
	acme := auditPageOf(t, rec)
	if rec.Code != http.StatusOK || len(acme.Entries) == 0 || acme.Entries[0].Action != core.AuditTokenCreate || acme.Entries[0].Actor.Name != "hubot" {
		t.Fatalf("acme audit = %d %+v", rec.Code, acme)
	}
	if strings.Contains(rec.Body.String(), value) || !strings.Contains(string(acme.Entries[0].Detail), `"id":`+strconv.FormatInt(tok.ID, 10)) {
		t.Fatalf("token.create row = %s", acme.Entries[0].Detail)
	}

	// a viewer and an agent token, even an owner's, are refused; a non-member sees no workspace
	uitest.WantError(t, e.Board(t, e.Hubot, "GET", "/api/v1/audit", ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Bearer(t, value, "GET", "/api/v1/w/acme/audit", ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Board(t, e.Owner, "GET", "/api/v1/w/acme/audit", ""), http.StatusNotFound, "not_found")

	// the server-wide rows: a plan defined, read by the CardOut admin alone
	if rec := e.Board(t, e.Owner, "PUT", "/api/v1/admin/plans/pro", `{"maxRepos":5}`); rec.Code != http.StatusOK {
		t.Fatalf("set plan = %d %s", rec.Code, rec.Body)
	}
	rec = e.Board(t, e.Owner, "GET", "/api/v1/admin/audit", "")
	server := auditPageOf(t, rec)
	if rec.Code != http.StatusOK || len(server.Entries) != 1 || server.Entries[0].Action != core.AuditPlanSet || server.Entries[0].Actor.Name != "octocat" {
		t.Fatalf("server audit = %d %+v", rec.Code, server)
	}
	uitest.WantError(t, e.Board(t, e.Hubot, "GET", "/api/v1/admin/audit", ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.Board(t, e.Hubot, "GET", "/api/v1/admin/audit?limit=0", ""), http.StatusConflict, "forbidden")
}
