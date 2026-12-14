package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// execAt runs SQL on the SQLite database at path, as the store creates no workspace on SQLite.
func execAt(t *testing.T, path, q string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// created decodes the object a 201 answers with.
func created[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// scopedEnv has a repo with a card in the default workspace (repoA) and in acme (repoB), which
// octocat owns; hubot owns beta, which octocat is not in.
func scopedEnv(t *testing.T) (e *wsEnv, defKey, acmeKey string) {
	t.Helper()
	e = newWSEnv(t)
	e.addWorkspace(t, "acme", map[string]string{"octocat": "owner"})
	e.addWorkspace(t, "beta", map[string]string{"hubot": "owner"})
	if r := created[core.Repo](t, e.as(t, e.owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/d"}`)); r.Hash != repoA {
		t.Fatalf("default repo = %s", r.Hash)
	}
	if r := created[core.Repo](t, e.as(t, e.owner, "POST", "/api/v1/w/acme/repos", `{"url":"https://github.com/o/a"}`)); r.Hash != repoB || r.Workspace != "acme" {
		t.Fatalf("acme repo = %s in %q", r.Hash, r.Workspace)
	}
	defKey = created[core.Card](t, e.as(t, e.owner, "POST", "/api/v1/repos/"+repoA+"/cards", `{"type":"task","subject":"d"}`)).Key
	acmeKey = created[core.Card](t, e.as(t, e.owner, "POST", "/api/v1/w/acme/repos/"+repoB+"/cards", `{"type":"task","subject":"a"}`)).Key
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
	if got := hashesOf(t, e.as(t, e.owner, "GET", "/api/v1/repos", "")); strings.Join(got, ",") != repoA {
		t.Fatalf("default repos = %v", got)
	}
	if got := hashesOf(t, e.as(t, e.owner, "GET", "/api/v1/w/default/repos", "")); strings.Join(got, ",") != repoA {
		t.Fatalf("/w/default repos = %v", got)
	}
	if got := hashesOf(t, e.as(t, e.owner, "GET", "/api/v1/w/acme/repos", "")); strings.Join(got, ",") != repoB {
		t.Fatalf("acme repos = %v", got)
	}
	rec := e.as(t, e.owner, "GET", "/api/v1/w/acme/overview", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), repoA) || !strings.Contains(rec.Body.String(), repoB) {
		t.Fatalf("acme overview = %d %s", rec.Code, rec.Body)
	}

	rec = e.as(t, e.owner, "GET", "/api/v1/w/acme/cards/"+acmeKey, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"activity":[{`) {
		t.Fatalf("own card = %d %s", rec.Code, rec.Body)
	}
	if rec := e.as(t, e.owner, "GET", "/api/v1/w/acme/cards/CO-1", ""); !strings.Contains(rec.Body.String(), acmeKey) {
		t.Fatalf("short key in acme = %d %s", rec.Code, rec.Body)
	}
	for _, req := range []struct{ method, path, body string }{
		{"GET", "/api/v1/w/acme/cards/" + defKey, ""},
		{"GET", "/api/v1/w/acme/cards/" + defKey + "/tree", ""},
		{"POST", "/api/v1/w/acme/cards/" + defKey + "/comments", `{"text":"x"}`},
		{"GET", "/api/v1/cards/" + acmeKey, ""},
		{"PATCH", "/api/v1/cards/" + acmeKey, `{"subject":"x"}`},
		{"POST", "/api/v1/cards/" + acmeKey + "/comments", `{"text":"x"}`},
		{"GET", "/api/v1/w/acme/repos/" + repoA + "/cards", ""},
		{"GET", "/api/v1/w/acme/repos/" + repoA + "/counts", ""},
		{"GET", "/api/v1/w/acme/repos/" + repoA + "/rules", ""},
		{"GET", "/api/v1/w/acme/repos/" + repoA + "/runs", ""},
		{"GET", "/api/v1/w/acme/repos/" + repoA + "/events", ""},
		{"POST", "/api/v1/w/acme/repos/" + repoA + "/cards", `{"type":"task","subject":"x"}`},
		{"PATCH", "/api/v1/w/acme/repos/" + repoA, `{"name":"x"}`},
		{"DELETE", "/api/v1/w/acme/repos/" + repoA, ""},
		{"GET", "/api/v1/repos/" + repoB + "/events", ""},
		{"GET", "/api/v1/repos/" + repoB + "/rules", ""},
		{"PATCH", "/api/v1/repos/" + repoB, `{"name":"x"}`},
		{"DELETE", "/api/v1/repos/" + repoB, ""},
		{"GET", "/api/v1/w/beta/repos", ""},
		{"GET", "/api/v1/w/nope/repos", ""},
	} {
		rec := e.as(t, e.owner, req.method, req.path, req.body)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Errorf("%s %s = %d %s, want 404 not_found", req.method, req.path, rec.Code, rec.Body)
		}
	}
	// with no GitHub login, as an agent or token, only the default workspace is there
	wantError(t, e.as(t, nil, "GET", "/api/v1/w/acme/repos", ""), http.StatusNotFound, "not_found")
	wantError(t, e.as(t, nil, "GET", "/api/v1/cards/"+acmeKey, ""), http.StatusNotFound, "not_found")
	wantError(t, e.as(t, e.owner, "POST", "/api/v1/w/acme/repos", `{"url":"https://github.com/o/x","workspace":"default"}`),
		http.StatusBadRequest, "invalid")

	if rec := e.as(t, e.owner, "GET", "/api/v1/w/acme/cards/"+acmeKey, ""); strings.Contains(rec.Body.String(), `"subject":"x"`) {
		t.Fatalf("a write through another workspace changed the card: %s", rec.Body)
	}
}

// TestMCPSeesTheDefaultWorkspace: every MCP tool runs in the default workspace, so another
// workspace's card and repo are not found.
func TestMCPSeesTheDefaultWorkspace(t *testing.T) {
	e, defKey, acmeKey := scopedEnv(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	sess := mcpSession(t, srv.URL)
	if c := call[core.Card](t, sess, "card_get", map[string]any{"key": defKey}); c.Key != defKey {
		t.Fatalf("card_get default = %s", c.Key)
	}
	callFail(t, sess, "card_get", map[string]any{"key": acmeKey}, "not_found")
	callFail(t, sess, "card_pick", map[string]any{"key": acmeKey, "agent": "claude"}, "not_found")
	callFail(t, sess, "run_report", map[string]any{"repo": repoB, "agent": "claude", "reason": "done", "cards": []any{}}, "not_found")
}

// TestAllEventsStaysInItsWorkspace: the every-repo stream of a workspace sends no change of
// another workspace's repos.
func TestAllEventsStaysInItsWorkspace(t *testing.T) {
	e, _, _ := scopedEnv(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	s := openStream(t, srv.URL+"/api/v1/events")
	post := func(path string) {
		t.Helper()
		req, err := http.NewRequest("POST", srv.URL+path, strings.NewReader(`{"type":"task","subject":"s"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.AddCookie(e.owner)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("POST %s = %d", path, resp.StatusCode)
		}
	}
	post("/api/v1/w/acme/repos/" + repoB + "/cards")
	post("/api/v1/repos/" + repoA + "/cards")
	if b := s.next(t); !strings.Contains(b, `"repo":"`+repoA+`"`) {
		t.Fatalf("first change on the default stream = %q, want %s's", b, repoA)
	}
}

// TestBackgroundJobsAcrossWorkspaces: the merge check and the issue sync each reach the repos
// of every workspace.
func TestBackgroundJobsAcrossWorkspaces(t *testing.T) {
	ctx := context.Background()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cardout.db")
	raw := openStoreAt(t, path, sqlstore.WithSecret(box))
	execAt(t, path, "INSERT INTO workspaces (slug, name, plan, created_at) VALUES ('acme', 'Acme', 'unlimited', 't')")
	acme, err := raw.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	b := NewBroker(zerolog.Nop())
	st := Notifying(raw, b)
	rd := newFakeReader()
	mc := NewMergeChecker(st, rd, b, zerolog.Nop())
	gh := newSyncAPI()
	is := NewIssueSyncer(st, gh, b, zerolog.Nop())

	token := ownToken
	var keys, issueKeys []string
	for i, ws := range []int64{core.DefaultWorkspace, acme} {
		// the same GitHub repository, registered in each workspace
		const url = "https://github.com/octo/issues"
		repo, err := st.CreateRepo(ctx, core.NewRepo{URL: url, Workspace: ws, Token: &token})
		if err != nil {
			t.Fatal(err)
		}
		imp, err := st.ImportIssues(ctx, repo.Hash, []core.NewIssue{{
			Issue: core.Issue{Number: 4 + i, URL: url + "/issues/" + string(rune('4'+i))}, Type: "task", Subject: "s"}}, ada)
		if err != nil {
			t.Fatal(err)
		}
		key := imp.Imported[0].Key
		ac := []string{"done"}
		if _, err := st.UpdateCard(ctx, key, core.CardPatch{AC: &ac}, ada); err != nil {
			t.Fatal(err)
		}
		if _, err := st.QueueCard(ctx, key, "", ada); err != nil {
			t.Fatal(err)
		}
		c, err := st.PickCard(ctx, key, nil, worker)
		if err != nil {
			t.Fatal(err)
		}
		by := worker
		by.Token = c.PickToken
		for _, to := range []string{"planning", "processing", "verifying"} {
			if _, err := st.SetStatus(ctx, key, to, "to "+to, by); err != nil {
				t.Fatal(err)
			}
		}
		if i == 0 {
			rd.push(url, gitsrc.Commit{SHA: sha(1), At: time.Now().Add(-time.Hour)})
		}
		base := sha(1)
		if err := st.SetVerifyBase(ctx, key, &base); err != nil {
			t.Fatal(err)
		}
		if _, err := st.PassCard(ctx, key, "green", by); err != nil {
			t.Fatal(err)
		}
		rd.push(url, gitsrc.Commit{SHA: sha(2 + i), Trailers: []string{key}, At: time.Now()})
		keys = append(keys, key)
		issueKeys = append(issueKeys, "#"+string(rune('4'+i)))
	}
	mc.checkAll(ctx)
	for _, key := range keys {
		c, err := st.GetCard(ctx, key)
		if err != nil || c.Status != "merged" {
			t.Fatalf("%s after the merge check = %s, %v; want merged", key, c.Status, err)
		}
	}
	is.syncAll(ctx)
	calls := strings.Join(gh.take(), "\n")
	for _, n := range issueKeys {
		if !strings.Contains(calls, "close "+n) && !strings.Contains(calls, "comment "+n) {
			t.Fatalf("issue sync wrote nothing to issue %s:\n%s", n, calls)
		}
	}
}
