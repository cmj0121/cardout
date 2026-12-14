package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// scopedEnv has a repo with a card in the default workspace (apptest.RepoA) and in acme (apptest.RepoB), which
// uitest.Octocat owns; hubot owns beta, which uitest.Octocat is not in.
func scopedEnv(t *testing.T) (e *uitest.WS, defKey, acmeKey string) {
	t.Helper()
	e = uitest.NewWS(t)
	e.AddWorkspace(t, "acme", map[string]string{"octocat": "owner"})
	e.AddWorkspace(t, "beta", map[string]string{"hubot": "owner"})
	if r := uitest.Created[core.Repo](t, e.As(t, e.Owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/d"}`)); r.Hash != apptest.RepoA {
		t.Fatalf("default repo = %s", r.Hash)
	}
	if r := uitest.Created[core.Repo](t, e.As(t, e.Owner, "POST", "/api/v1/w/acme/repos", `{"url":"https://github.com/o/a"}`)); r.Hash != apptest.RepoB || r.Workspace != "acme" {
		t.Fatalf("acme repo = %s in %q", r.Hash, r.Workspace)
	}
	defKey = uitest.Created[core.Card](t, e.As(t, e.Owner, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"d"}`)).Key
	acmeKey = uitest.Created[core.Card](t, e.As(t, e.Owner, "POST", "/api/v1/w/acme/repos/"+apptest.RepoB+"/cards", `{"type":"task","subject":"a"}`)).Key
	return e, defKey, acmeKey
}

func hashesOf(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var repos []core.Repo
	if err := json.Unmarshal(rec.Body.Bytes(), &repos); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range repos {
		out = append(out, r.Hash)
	}
	return out
}

// TestWorkspaceRoutes: /api/v1/... is the default workspace and /api/v1/w/:slug/... the workspace
// :slug; another workspace's card key, repo hash and activity answer not_found, never forbidden.
func TestWorkspaceRoutes(t *testing.T) {
	e, defKey, acmeKey := scopedEnv(t)
	if got := hashesOf(t, e.As(t, e.Owner, "GET", "/api/v1/repos", "")); strings.Join(got, ",") != apptest.RepoA {
		t.Fatalf("default repos = %v", got)
	}
	if got := hashesOf(t, e.As(t, e.Owner, "GET", "/api/v1/w/default/repos", "")); strings.Join(got, ",") != apptest.RepoA {
		t.Fatalf("/w/default repos = %v", got)
	}
	if got := hashesOf(t, e.As(t, e.Owner, "GET", "/api/v1/w/acme/repos", "")); strings.Join(got, ",") != apptest.RepoB {
		t.Fatalf("acme repos = %v", got)
	}
	rec := e.As(t, e.Owner, "GET", "/api/v1/w/acme/overview", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), apptest.RepoA) || !strings.Contains(rec.Body.String(), apptest.RepoB) {
		t.Fatalf("acme overview = %d %s", rec.Code, rec.Body)
	}

	rec = e.As(t, e.Owner, "GET", "/api/v1/w/acme/cards/"+acmeKey, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"activity":[{`) {
		t.Fatalf("own card = %d %s", rec.Code, rec.Body)
	}
	if rec := e.As(t, e.Owner, "GET", "/api/v1/w/acme/cards/CO-1", ""); !strings.Contains(rec.Body.String(), acmeKey) {
		t.Fatalf("short key in acme = %d %s", rec.Code, rec.Body)
	}
	for _, req := range []struct{ method, path, body string }{
		{"GET", "/api/v1/w/acme/cards/" + defKey, ""},
		{"GET", "/api/v1/w/acme/cards/" + defKey + "/tree", ""},
		{"POST", "/api/v1/w/acme/cards/" + defKey + "/comments", `{"text":"x"}`},
		{"GET", "/api/v1/cards/" + acmeKey, ""},
		{"PATCH", "/api/v1/cards/" + acmeKey, `{"subject":"x"}`},
		{"POST", "/api/v1/cards/" + acmeKey + "/comments", `{"text":"x"}`},
		{"GET", "/api/v1/w/acme/repos/" + apptest.RepoA + "/cards", ""},
		{"GET", "/api/v1/w/acme/repos/" + apptest.RepoA + "/counts", ""},
		{"GET", "/api/v1/w/acme/repos/" + apptest.RepoA + "/rules", ""},
		{"GET", "/api/v1/w/acme/repos/" + apptest.RepoA + "/runs", ""},
		{"GET", "/api/v1/w/acme/repos/" + apptest.RepoA + "/events", ""},
		{"POST", "/api/v1/w/acme/repos/" + apptest.RepoA + "/cards", `{"type":"task","subject":"x"}`},
		{"PATCH", "/api/v1/w/acme/repos/" + apptest.RepoA, `{"name":"x"}`},
		{"DELETE", "/api/v1/w/acme/repos/" + apptest.RepoA, ""},
		{"GET", "/api/v1/repos/" + apptest.RepoB + "/events", ""},
		{"GET", "/api/v1/repos/" + apptest.RepoB + "/rules", ""},
		{"PATCH", "/api/v1/repos/" + apptest.RepoB, `{"name":"x"}`},
		{"DELETE", "/api/v1/repos/" + apptest.RepoB, ""},
		{"GET", "/api/v1/w/beta/repos", ""},
		{"GET", "/api/v1/w/nope/repos", ""},
	} {
		rec := e.As(t, e.Owner, req.method, req.path, req.body)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Errorf("%s %s = %d %s, want 404 not_found", req.method, req.path, rec.Code, rec.Body)
		}
	}
	// with no GitHub login, as an agent or token, only the default workspace is there
	uitest.WantError(t, e.As(t, nil, "GET", "/api/v1/w/acme/repos", ""), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.As(t, nil, "GET", "/api/v1/cards/"+acmeKey, ""), http.StatusNotFound, "not_found")
	uitest.WantError(t, e.As(t, e.Owner, "POST", "/api/v1/w/acme/repos", `{"url":"https://github.com/o/x","workspace":"default"}`),
		http.StatusBadRequest, "invalid")

	if rec := e.As(t, e.Owner, "GET", "/api/v1/w/acme/cards/"+acmeKey, ""); strings.Contains(rec.Body.String(), `"subject":"x"`) {
		t.Fatalf("a write through another workspace changed the card: %s", rec.Body)
	}
}

// TestMCPSeesTheDefaultWorkspace: every MCP tool runs in the default workspace, so another
// workspace's card and repo are not found.
func TestMCPSeesTheDefaultWorkspace(t *testing.T) {
	e, defKey, acmeKey := scopedEnv(t)
	srv := httptest.NewServer(e.H)
	t.Cleanup(srv.Close)
	sess := uitest.MCPSession(t, srv.URL)
	if c := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": defKey}); c.Key != defKey {
		t.Fatalf("card_get default = %s", c.Key)
	}
	uitest.CallFail(t, sess, "card_get", map[string]any{"key": acmeKey}, "not_found")
	uitest.CallFail(t, sess, "card_pick", map[string]any{"key": acmeKey, "agent": "claude"}, "not_found")
	uitest.CallFail(t, sess, "run_report", map[string]any{"repo": apptest.RepoB, "agent": "claude", "reason": "done", "cards": []any{}}, "not_found")
}

// TestAllEventsStaysInItsWorkspace: the every-repo stream of a workspace sends no change of
// another workspace's repos.
func TestAllEventsStaysInItsWorkspace(t *testing.T) {
	e, _, _ := scopedEnv(t)
	srv := httptest.NewServer(e.H)
	t.Cleanup(srv.Close)
	s := uitest.OpenStream(t, srv.URL+"/api/v1/events")
	post := func(path string) {
		t.Helper()
		req, err := http.NewRequest("POST", srv.URL+path, strings.NewReader(`{"type":"task","subject":"s"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.AddCookie(e.Owner)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("POST %s = %d", path, resp.StatusCode)
		}
	}
	post("/api/v1/w/acme/repos/" + apptest.RepoB + "/cards")
	post("/api/v1/repos/" + apptest.RepoA + "/cards")
	if b := s.Next(t); !strings.Contains(b, `"repo":"`+apptest.RepoA+`"`) {
		t.Fatalf("first change on the default stream = %q, want %s's", b, apptest.RepoA)
	}
}

// TestTouchedStaysInScope: ?touched= reaches what the plain list reaches and no more: another
// workspace's card is not named through a repository of this one, and a repository of another
// workspace is refused with it as it is without.
func TestTouchedStaysInScope(t *testing.T) {
	e, defKey, acmeKey := scopedEnv(t)
	both := "?touched=" + defKey + "&touched=" + acmeKey
	for path, want := range map[string]string{
		"/api/v1/repos/" + apptest.RepoA + "/cards" + both:                   defKey,
		"/api/v1/w/acme/repos/" + apptest.RepoB + "/cards" + both:            acmeKey,
		"/api/v1/w/acme/repos/" + apptest.RepoB + "/cards?touched=" + defKey: "",
	} {
		rec := e.As(t, e.Owner, "GET", path, "")
		if got := keys(uitest.Decode[[]core.Card](t, rec, http.StatusOK)); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	for _, path := range []string{
		"/api/v1/w/acme/repos/" + apptest.RepoA + "/cards",
		"/api/v1/repos/" + apptest.RepoB + "/cards",
		"/api/v1/w/beta/repos/" + apptest.RepoA + "/cards",
	} {
		plain, touched := e.As(t, e.Owner, "GET", path, ""), e.As(t, e.Owner, "GET", path+both, "")
		if plain.Code < 400 || plain.Code != touched.Code || plain.Body.String() != touched.Body.String() {
			t.Errorf("%s: touched answers %d %s, the plain list %d %s", path, touched.Code, touched.Body, plain.Code, plain.Body)
		}
	}
}
