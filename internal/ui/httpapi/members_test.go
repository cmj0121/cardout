package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

// memberAPI finds the GitHub accounts uitest.Octocat, hubot, monalisa and ghost.
var memberAPI = uitest.GitHub{Account: uitest.Octocat, Accounts: map[string]gitsrc.GitHubUser{
	"octocat":  uitest.Octocat,
	"hubot":    {ID: uitest.GhID("hubot"), Login: "hubot"},
	"monalisa": {ID: uitest.GhID("monalisa"), Login: "monalisa"},
	"ghost":    {ID: uitest.GhID("ghost"), Login: "ghost"},
}}

func members(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var list []core.Member
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range list {
		out = append(out, m.Login+":"+m.Role)
	}
	return out
}

// svcCaller sends a browser's requests, from another machine, to a service-mode server.
type svcCaller struct {
	e *uitest.Svc
	h http.Handler
}

func (c svcCaller) do(t *testing.T, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return c.e.Do(t, c.h, uitest.Browser(cookie), method, path, body)
}

func TestMembersAPI(t *testing.T) {
	e := uitest.NewWS(t, server.WithGitHubAPI(memberAPI))
	e.AddWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "member"})
	const base = "/api/v1/w/acme/members"
	id := func(login string) string { return strconv.FormatInt(uitest.GhID(login), 10) }

	// member and viewer roles may not manage members
	for _, r := range []struct{ method, path, body string }{
		{"GET", base, ""},
		{"POST", base, `{"login":"monalisa"}`},
		{"PATCH", base + "/" + id("octocat"), `{"role":"viewer"}`},
		{"DELETE", base + "/" + id("octocat"), ""},
	} {
		uitest.WantError(t, e.As(t, e.Other, r.method, r.path, r.body), http.StatusConflict, "forbidden")
	}

	// an owner adds by GitHub login, at once and identified by the user id
	rec := e.As(t, e.Owner, "POST", base, `{"login":"MonaLisa","role":"admin"}`)
	var added core.Member
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &added) != nil ||
		added != (core.Member{UserID: uitest.GhID("monalisa"), Login: "monalisa", Role: "admin"}) {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, e.As(t, e.Owner, "POST", base, `{"login":"monalisa"}`), http.StatusConflict, "conflict")
	uitest.WantError(t, e.As(t, e.Owner, "POST", base, `{"login":"nobody"}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, e.As(t, e.Owner, "POST", base, `{"login":""}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, e.As(t, e.Owner, "POST", base, `{"login":"ghost","role":"king"}`), http.StatusBadRequest, "invalid")
	if got := members(t, e.As(t, e.Owner, "GET", base, "")); strings.Join(got, " ") != "octocat:owner monalisa:admin hubot:member" {
		t.Fatalf("members = %v", got)
	}

	// the added login sees the workspace on its next sign-in, with no step to accept
	mona := e.SignIn(t, "monalisa")
	if got := listed(t, e.As(t, mona, "GET", "/api/v1/workspaces", "")); !slices.Contains(got, "acme:admin") {
		t.Fatalf("monalisa's workspaces = %v", got)
	}
	if rec := e.As(t, mona, "GET", "/api/v1/w/acme/repos", ""); rec.Code != http.StatusOK {
		t.Fatalf("monalisa reads acme: %d %s", rec.Code, rec.Body)
	}

	// an admin manages everyone but owners
	uitest.WantError(t, e.As(t, mona, "POST", base, `{"login":"ghost","role":"owner"}`), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.As(t, mona, "PATCH", base+"/"+id("octocat"), `{"role":"member"}`), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.As(t, mona, "PATCH", base+"/"+id("hubot"), `{"role":"owner"}`), http.StatusConflict, "forbidden")
	uitest.WantError(t, e.As(t, mona, "DELETE", base+"/"+id("octocat"), ""), http.StatusConflict, "forbidden")
	if rec := e.As(t, mona, "PATCH", base+"/"+id("hubot"), `{"role":"viewer"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"role":"viewer"`) {
		t.Fatalf("admin sets viewer = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, e.As(t, mona, "PATCH", base+"/x", `{"role":"viewer"}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, e.As(t, mona, "PATCH", base+"/"+id("ghost"), `{"role":"viewer"}`), http.StatusNotFound, "not_found")

	// the last owner stays
	uitest.WantError(t, e.As(t, e.Owner, "PATCH", base+"/"+id("octocat"), `{"role":"admin"}`), http.StatusConflict, "conflict")
	uitest.WantError(t, e.As(t, e.Owner, "DELETE", base+"/"+id("octocat"), ""), http.StatusConflict, "conflict")

	// a removed member is out from the next request
	if rec := e.As(t, e.Other, "GET", "/api/v1/w/acme/repos", ""); rec.Code != http.StatusOK {
		t.Fatalf("hubot before removal: %d", rec.Code)
	}
	if rec := e.As(t, mona, "DELETE", base+"/"+id("hubot"), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, e.As(t, e.Other, "GET", "/api/v1/w/acme/repos", ""), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.As(t, e.Other, "GET", base, ""), http.StatusNotFound, "not_found")
	if got := members(t, e.As(t, e.Owner, "GET", base, "")); strings.Join(got, " ") != "octocat:owner monalisa:admin" {
		t.Fatalf("members after removal = %v", got)
	}
}

func TestMembersNeedGitHub(t *testing.T) {
	e := uitest.NewWS(t, server.WithGitHubAPI(nil))
	e.AddWorkspace(t, "acme", map[string]string{"octocat": "owner"})
	uitest.WantError(t, e.As(t, e.Owner, "POST", "/api/v1/w/acme/members", `{"login":"hubot"}`), http.StatusBadRequest, "invalid")
	e = uitest.NewWS(t, server.WithGitHubAPI(uitest.GitHub{Err: &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited}}))
	e.AddWorkspace(t, "acme", map[string]string{"octocat": "owner"})
	uitest.WantError(t, e.As(t, e.Owner, "POST", "/api/v1/w/acme/members", `{"login":"hubot"}`), http.StatusBadGateway, "unavailable")
}

// A member's open event stream of a workspace ends once they are removed from it.
func TestRemovedMemberStreamEnds(t *testing.T) {
	e := uitest.NewWS(t, server.WithGitHubAPI(memberAPI))
	e.AddWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "member"})
	srv := httptest.NewServer(e.H)
	t.Cleanup(srv.Close)
	req, err := http.NewRequest("GET", srv.URL+"/api/v1/w/acme/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(e.Other)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream = %d", resp.StatusCode)
	}
	ended := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		var seen []string
		for sc.Scan() {
			seen = append(seen, sc.Text())
		}
		ended <- strings.Join(seen, "\n")
	}()
	if rec := e.As(t, e.Owner, "DELETE", "/api/v1/w/acme/members/"+strconv.FormatInt(uitest.GhID("hubot"), 10), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	select {
	case got := <-ended:
		if !strings.Contains(got, "event: ready") || strings.Contains(got, "members") {
			t.Fatalf("stream = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the removed member's stream is still open")
	}
}

func TestMembersInServiceMode(t *testing.T) {
	e := uitest.NewSvc(t)
	ctx := context.Background()
	h := e.Wrapped(t, e.Listen)
	c := svcCaller{e: e, h: h}

	// a signed-in account in no workspace counts as signed out
	if rec := c.do(t, "GET", "/api/v1/repos", "", e.Other); rec.Code != http.StatusUnauthorized {
		t.Fatalf("mallory before joining = %d", rec.Code)
	}
	if _, err := e.St.AddMember(ctx, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: uitest.GhID("mallory"), Login: "mallory", Role: core.RoleViewer}); err != nil {
		t.Fatal(err)
	}
	if rec := c.do(t, "GET", "/api/v1/repos", "", e.Other); rec.Code != http.StatusOK {
		t.Fatalf("mallory as a member of default = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(t, "GET", "/api/v1/workspaces", "", e.Other); !strings.Contains(rec.Body.String(), `"role":"viewer"`) {
		t.Fatalf("mallory's workspaces = %s", rec.Body)
	}
	// only the owner reaches MCP and metrics, and an OAuth grant
	for _, p := range []string{"/mcp", surface.Metrics} {
		if rec := c.do(t, "GET", p, "", e.Other); rec.Code != http.StatusForbidden {
			t.Errorf("mallory %s = %d, want 403", p, rec.Code)
		}
	}
	// a viewer may not manage members; the owner (by CARDOUT_OWNER) may, without a member row
	if rec := c.do(t, "GET", "/api/v1/members", "", e.Other); rec.Code != http.StatusConflict {
		t.Fatalf("viewer lists members = %d", rec.Code)
	}
	if rec := c.do(t, "GET", "/api/v1/members", "", e.Owner); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"login":"mallory"`) {
		t.Fatalf("owner lists members = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(t, "DELETE", "/api/v1/members/"+strconv.FormatInt(uitest.GhID("mallory"), 10), "", e.Owner); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(t, "GET", "/api/v1/repos", "", e.Other); rec.Code != http.StatusUnauthorized {
		t.Fatalf("mallory after removal = %d", rec.Code)
	}
}
