package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

// memberAPI finds the GitHub accounts octocat, hubot, monalisa and ghost.
var memberAPI = fakeGitHubAPI{user: octocat, users: map[string]gitsrc.GitHubUser{
	"octocat":  octocat,
	"hubot":    {ID: ghID("hubot"), Login: "hubot"},
	"monalisa": {ID: ghID("monalisa"), Login: "monalisa"},
	"ghost":    {ID: ghID("ghost"), Login: "ghost"},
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
	e *svcEnv
	h http.Handler
}

func (c svcCaller) do(t *testing.T, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return c.e.do(t, c.h, svcClient{remote: svcRemote, host: svcHost, header: map[string]string{"Origin": svcPublic}, cookie: cookie}, method, path, body)
}

func (e *wsEnv) signIn(t *testing.T, login string) *http.Cookie {
	t.Helper()
	v, err := e.st.SignIn(context.Background(), core.GitHubAccount{UserID: ghID(login), Login: login, Name: login, Token: "gho_" + login}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: sessionCookie, Value: v}
}

func TestMembersAPI(t *testing.T) {
	e := newWSEnv(t, WithGitHubAPI(memberAPI))
	e.addWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "member"})
	const base = "/api/v1/w/acme/members"
	id := func(login string) string { return strconv.FormatInt(ghID(login), 10) }

	// member and viewer roles may not manage members
	for _, r := range []struct{ method, path, body string }{
		{"GET", base, ""},
		{"POST", base, `{"login":"monalisa"}`},
		{"PATCH", base + "/" + id("octocat"), `{"role":"viewer"}`},
		{"DELETE", base + "/" + id("octocat"), ""},
	} {
		wantError(t, e.as(t, e.other, r.method, r.path, r.body), http.StatusConflict, "forbidden")
	}

	// an owner adds by GitHub login, at once and identified by the user id
	rec := e.as(t, e.owner, "POST", base, `{"login":"MonaLisa","role":"admin"}`)
	var added core.Member
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &added) != nil ||
		added != (core.Member{UserID: ghID("monalisa"), Login: "monalisa", Role: "admin"}) {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.as(t, e.owner, "POST", base, `{"login":"monalisa"}`), http.StatusConflict, "conflict")
	wantError(t, e.as(t, e.owner, "POST", base, `{"login":"nobody"}`), http.StatusBadRequest, "invalid")
	wantError(t, e.as(t, e.owner, "POST", base, `{"login":""}`), http.StatusBadRequest, "invalid")
	wantError(t, e.as(t, e.owner, "POST", base, `{"login":"ghost","role":"king"}`), http.StatusBadRequest, "invalid")
	if got := members(t, e.as(t, e.owner, "GET", base, "")); strings.Join(got, " ") != "octocat:owner monalisa:admin hubot:member" {
		t.Fatalf("members = %v", got)
	}

	// the added login sees the workspace on its next sign-in, with no step to accept
	mona := e.signIn(t, "monalisa")
	if got := listed(t, e.as(t, mona, "GET", "/api/v1/workspaces", "")); !slices.Contains(got, "acme:admin") {
		t.Fatalf("monalisa's workspaces = %v", got)
	}
	if rec := e.as(t, mona, "GET", "/api/v1/w/acme/repos", ""); rec.Code != http.StatusOK {
		t.Fatalf("monalisa reads acme: %d %s", rec.Code, rec.Body)
	}

	// an admin manages everyone but owners
	wantError(t, e.as(t, mona, "POST", base, `{"login":"ghost","role":"owner"}`), http.StatusConflict, "forbidden")
	wantError(t, e.as(t, mona, "PATCH", base+"/"+id("octocat"), `{"role":"member"}`), http.StatusConflict, "forbidden")
	wantError(t, e.as(t, mona, "PATCH", base+"/"+id("hubot"), `{"role":"owner"}`), http.StatusConflict, "forbidden")
	wantError(t, e.as(t, mona, "DELETE", base+"/"+id("octocat"), ""), http.StatusConflict, "forbidden")
	if rec := e.as(t, mona, "PATCH", base+"/"+id("hubot"), `{"role":"viewer"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"role":"viewer"`) {
		t.Fatalf("admin sets viewer = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.as(t, mona, "PATCH", base+"/x", `{"role":"viewer"}`), http.StatusBadRequest, "invalid")
	wantError(t, e.as(t, mona, "PATCH", base+"/"+id("ghost"), `{"role":"viewer"}`), http.StatusNotFound, "not_found")

	// the last owner stays
	wantError(t, e.as(t, e.owner, "PATCH", base+"/"+id("octocat"), `{"role":"admin"}`), http.StatusConflict, "conflict")
	wantError(t, e.as(t, e.owner, "DELETE", base+"/"+id("octocat"), ""), http.StatusConflict, "conflict")

	// a removed member is out from the next request
	if rec := e.as(t, e.other, "GET", "/api/v1/w/acme/repos", ""); rec.Code != http.StatusOK {
		t.Fatalf("hubot before removal: %d", rec.Code)
	}
	if rec := e.as(t, mona, "DELETE", base+"/"+id("hubot"), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.as(t, e.other, "GET", "/api/v1/w/acme/repos", ""), http.StatusNotFound, "not_found")
	wantError(t, e.as(t, e.other, "GET", base, ""), http.StatusNotFound, "not_found")
	if got := members(t, e.as(t, e.owner, "GET", base, "")); strings.Join(got, " ") != "octocat:owner monalisa:admin" {
		t.Fatalf("members after removal = %v", got)
	}
}

func TestMembersNeedGitHub(t *testing.T) {
	e := newWSEnv(t, WithGitHubAPI(nil))
	e.addWorkspace(t, "acme", map[string]string{"octocat": "owner"})
	wantError(t, e.as(t, e.owner, "POST", "/api/v1/w/acme/members", `{"login":"hubot"}`), http.StatusBadRequest, "invalid")
	e = newWSEnv(t, WithGitHubAPI(fakeGitHubAPI{err: &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited}}))
	e.addWorkspace(t, "acme", map[string]string{"octocat": "owner"})
	wantError(t, e.as(t, e.owner, "POST", "/api/v1/w/acme/members", `{"login":"hubot"}`), http.StatusBadGateway, "unavailable")
}

// A member's open event stream of a workspace ends once they are removed from it.
func TestRemovedMemberStreamEnds(t *testing.T) {
	e := newWSEnv(t, WithGitHubAPI(memberAPI))
	e.addWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "member"})
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	req, err := http.NewRequest("GET", srv.URL+"/api/v1/w/acme/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(e.other)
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
	if rec := e.as(t, e.owner, "DELETE", "/api/v1/w/acme/members/"+strconv.FormatInt(ghID("hubot"), 10), ""); rec.Code != http.StatusNoContent {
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
	e := newSvcEnv(t)
	ctx := context.Background()
	h := e.wrapped(t, e.listen)
	c := svcCaller{e: e, h: h}

	// a signed-in account in no workspace counts as signed out
	if rec := c.do(t, "GET", "/api/v1/repos", "", e.other); rec.Code != http.StatusUnauthorized {
		t.Fatalf("mallory before joining = %d", rec.Code)
	}
	if _, err := e.st.AddMember(ctx, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: ghID("mallory"), Login: "mallory", Role: core.RoleViewer}); err != nil {
		t.Fatal(err)
	}
	if rec := c.do(t, "GET", "/api/v1/repos", "", e.other); rec.Code != http.StatusOK {
		t.Fatalf("mallory as a member of default = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(t, "GET", "/api/v1/workspaces", "", e.other); !strings.Contains(rec.Body.String(), `"role":"viewer"`) {
		t.Fatalf("mallory's workspaces = %s", rec.Body)
	}
	// only the owner reaches MCP and metrics, and an OAuth grant
	for _, p := range []string{"/mcp", metricsPath} {
		if rec := c.do(t, "GET", p, "", e.other); rec.Code != http.StatusForbidden {
			t.Errorf("mallory %s = %d, want 403", p, rec.Code)
		}
	}
	// a viewer may not manage members; the owner (by CARDOUT_OWNER) may, without a member row
	if rec := c.do(t, "GET", "/api/v1/members", "", e.other); rec.Code != http.StatusConflict {
		t.Fatalf("viewer lists members = %d", rec.Code)
	}
	if rec := c.do(t, "GET", "/api/v1/members", "", e.owner); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"login":"mallory"`) {
		t.Fatalf("owner lists members = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(t, "DELETE", "/api/v1/members/"+strconv.FormatInt(ghID("mallory"), 10), "", e.owner); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(t, "GET", "/api/v1/repos", "", e.other); rec.Code != http.StatusUnauthorized {
		t.Fatalf("mallory after removal = %d", rec.Code)
	}
}

// The owner's sign-in records them as an owner of the default workspace; another account signs
// in once it is a member of a workspace, and only then.
func TestServiceSignInMembers(t *testing.T) {
	e := newServiceAuthEnv(t, fakeGitHubAPI{user: octocat, emails: ownerEmails})
	ck, loc := e.start(t, "#/board")
	if rec := e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state"), ck); rec.Code != http.StatusFound {
		t.Fatalf("owner callback = %d", rec.Code)
	}
	list, err := e.st.ListMembers(context.Background(), core.DefaultWorkspace)
	if err != nil || !slices.Equal(list, []core.Member{{UserID: octocat.ID, Login: "octocat", Role: core.RoleOwner}}) {
		t.Fatalf("default's members = %+v, %v", list, err)
	}

	mallory := gitsrc.GitHubUser{ID: ghID("mallory"), Login: "mallory"}
	e = newServiceAuthEnv(t, fakeGitHubAPI{user: mallory})
	ck, loc = e.start(t, "#/board")
	if rec := e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state"), ck); rec.Code != http.StatusForbidden {
		t.Fatalf("callback of an account in no workspace = %d, want 403", rec.Code)
	}
	if _, err := e.st.AddMember(context.Background(), core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: mallory.ID, Login: "mallory", Role: core.RoleMember}); err != nil {
		t.Fatal(err)
	}
	ck, loc = e.start(t, "#/board")
	rec := e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state"), ck)
	s := cookieOf(rec, sessionCookie)
	if rec.Code != http.StatusFound || s == nil {
		t.Fatalf("member callback = %d", rec.Code)
	}
	if rec := e.do(t, req{path: "/api/v1/repos", cookies: []*http.Cookie{s}}); rec.Code != http.StatusOK {
		t.Fatalf("member /api/v1/repos = %d", rec.Code)
	}
	if list, err := e.st.ListMembers(context.Background(), core.DefaultWorkspace); err != nil || len(list) != 1 || list[0].Role != core.RoleMember {
		t.Fatalf("a member's sign-in changed the members: %+v, %v", list, err)
	}
	// a member may connect an application too, within their own workspaces
	rec = e.do(t, req{path: "/oauth/authorize?" + authorizeQuery(oauthRedirect).Encode(), cookies: []*http.Cookie{s}})
	if rec.Code != http.StatusOK {
		t.Fatalf("member's OAuth authorize = %d, want 200", rec.Code)
	}
}

func TestAdmitsSelfServe(t *testing.T) {
	au := &auth{selfServe: true, st: apptest.FakeStore{Err: errors.New("unread")}}
	if ok, err := au.admits(context.Background(), 1, "anyone"); !ok || err != nil {
		t.Fatalf("admits with self-serve workspaces = %v, %v", ok, err)
	}
	au.selfServe = false
	if ok, err := au.admits(context.Background(), 1, "anyone"); ok || err == nil {
		t.Fatalf("admits reading members = %v, %v", ok, err)
	}
}
