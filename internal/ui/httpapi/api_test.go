package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

type apiEnv struct {
	h    http.Handler
	path string
	rd   *apptest.Reader
	st   store.Store
}

func newAPI(t *testing.T, opts ...sqlstore.Option) *apiEnv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cardout.db")
	rd := apptest.NewReader()
	st := apptest.OpenStoreAt(t, path, opts...)
	return &apiEnv{h: newTestServer(zerolog.Nop(), st, WithReader(rd)), path: path, rd: rd, st: st}
}

func (e *apiEnv) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// ok sends a request, requires status want and decodes the body into T.
func ok[T any](t *testing.T, e *apiEnv, method, path, body string, want int) T {
	t.Helper()
	rec := e.do(t, method, path, body)
	if rec.Code != want {
		t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body.String(), want)
	}
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s %s: %v (%s)", method, path, err, rec.Body.String())
	}
	return v
}

var statusOf = map[string]int{
	"invalid":     http.StatusBadRequest,
	"cross_repo":  http.StatusBadRequest,
	"not_found":   http.StatusNotFound,
	"forbidden":   http.StatusConflict,
	"conflict":    http.StatusConflict,
	"unavailable": http.StatusBadGateway,
	"internal":    http.StatusInternalServerError,
}

// assertError checks the D3 error shape and status for code and returns the message.
func assertError(t *testing.T, rec *httptest.ResponseRecorder, code string) string {
	t.Helper()
	if rec.Code != statusOf[code] {
		t.Errorf("status = %d, want %d for %s (body %s)", rec.Code, statusOf[code], code, rec.Body.String())
	}
	var got struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Error.Code != code || got.Error.Message == "" {
		t.Errorf("body = %s, want error code %q with a message", rec.Body.String(), code)
	}
	return got.Error.Message
}

func (e *apiEnv) fail(t *testing.T, method, path, body, code string) {
	t.Helper()
	assertError(t, e.do(t, method, path, body), code)
}

func (e *apiEnv) setStatus(t *testing.T, key, status string) {
	t.Helper()
	db, err := sql.Open("sqlite", e.path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE cards SET status=? WHERE key=?", status, key); err != nil {
		t.Fatalf("set status: %v", err)
	}
}

func (e *apiEnv) seed(t *testing.T) {
	t.Helper()
	ok[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/cardout"}`, 201)
	ok[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/wisdom"}`, 201)
	ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"story","subject":"Epic"}`, 201)
	ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards",
		`{"type":"task","subject":"Task","summary":"s","ac":["a"],"parent":"`+apptest.KeyA(1)+`"}`, 201)
	ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"bug","subject":"Bug","place":"top"}`, 201)
	ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoB+"/cards", `{"type":"task","subject":"Other"}`, 201)
}

func keys(cards []core.Card) string {
	var out []string
	for _, c := range cards {
		out = append(out, c.Key)
	}
	return strings.Join(out, ",")
}

func TestReposAPI(t *testing.T) {
	e := newAPI(t)
	if rec := e.do(t, "GET", "/api/v1/repos", ""); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("empty list = %d %s, want 200 []", rec.Code, rec.Body.String())
	}

	r := ok[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"git@github.com:CMJ/CardOut.git","name":" cardout "}`, 201)
	if r.Hash != apptest.RepoA || r.Name != "cardout" || r.NextID != 1 || r.URL == nil || *r.URL != "https://github.com/cmj/cardout" || r.HasToken || r.ReadStatus != "ok" ||
		r.DefaultBranch == nil || *r.DefaultBranch != "main" {
		t.Errorf("created = %+v", r)
	}
	gen := ok[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/gen"}`, 201)
	if !regexp.MustCompile(`^[0-9A-F]{8}$`).MatchString(gen.Hash) {
		t.Errorf("generated hash = %q", gen.Hash)
	}
	if got := ok[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200); len(got) != 2 {
		t.Errorf("list = %+v, want 2 repos", got)
	}

	tests := []struct{ name, body, code string }{
		{"duplicate url", `{"url":"https://github.com/cmj/cardout/"}`, "conflict"},
		{"hash given", `{"hash":"` + apptest.RepoC + `","url":"https://example.invalid/x/y"}`, "invalid"},
		{"missing url", `{"name":"x"}`, "invalid"},
		{"local path", `{"url":"/tmp/repo"}`, "invalid"},
		{"token without secret", `{"url":"https://github.com/x/y","token":"t"}`, "invalid"},
		{"malformed json", `{"name":`, "invalid"},
		{"unknown field", `{"name":"x","extra":1}`, "invalid"},
		{"wrong case field", `{"NAME":"x"}`, "invalid"},
		{"wrong value type", `{"name":1}`, "invalid"},
		{"not an object", `["x"]`, "invalid"},
		{"trailing data", `{"name":"x"} {}`, "invalid"},
		{"empty body", ``, "invalid"},
		{"too large", `{"name":"` + strings.Repeat("x", maxBody) + `"}`, "invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { e.fail(t, "POST", "/api/v1/repos", tt.body, tt.code) })
	}
}

func TestCardsListAndCounts(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	base := "/api/v1/repos/" + apptest.RepoA

	if got := keys(ok[[]core.Card](t, e, "GET", base+"/cards", "", 200)); got != apptest.KeyA(3)+","+apptest.KeyA(1)+","+apptest.KeyA(2) {
		t.Errorf("rank order = %s", got)
	}
	if got := keys(ok[[]core.Card](t, e, "GET", base+"/cards?type=task&type=bug&status=initial", "", 200)); got != apptest.KeyA(3)+","+apptest.KeyA(2) {
		t.Errorf("filtered = %s", got)
	}
	if got := ok[map[string]int](t, e, "GET", base+"/counts", "", 200); got["initial"] != 3 {
		t.Errorf("counts = %v, want initial 3", got)
	}

	if got := keys(ok[[]core.Card](t, e, "GET", base+"/cards?q=tAS", "", 200)); got != apptest.KeyA(2) {
		t.Errorf("q subject = %s", got)
	}
	ok[core.Card](t, e, "PATCH", "/api/v1/cards/"+apptest.KeyA(3), `{"summary":"Cache miss"}`, 200)
	if got := keys(ok[[]core.Card](t, e, "GET", base+"/cards?q=cache", "", 200)); got != apptest.KeyA(3) {
		t.Errorf("q summary = %s", got)
	}
	if got := keys(ok[[]core.Card](t, e, "GET", base+"/cards?q=", "", 200)); got != apptest.KeyA(3)+","+apptest.KeyA(1)+","+apptest.KeyA(2) {
		t.Errorf("empty q = %s", got)
	}
	e.fail(t, "GET", base+"/cards?q="+strings.Repeat("x", 201), "", "invalid")
	e.fail(t, "GET", base+"/cards?status=nope", "", "invalid")
	e.fail(t, "GET", "/api/v1/repos/00000000/cards", "", "invalid")
	e.fail(t, "GET", "/api/v1/repos/00000000/counts", "", "invalid")
}

// TestCardListShapeAPI: a list, tree or list-returning mutation carries no activity, only the
// lastQueue and lastBlock summaries; one card carries its activity and both summaries.
func TestCardListShapeAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	ctx := context.Background()
	agent := core.Actor{Kind: "agent", Name: "claude"}
	queued := e.do(t, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/queue", `{}`)
	picked, err := e.st.PickCard(ctx, apptest.KeyA(2), nil, agent)
	if err != nil {
		t.Fatal(err)
	}
	agent.Token = picked.PickToken
	if _, err := e.st.BlockCard(ctx, apptest.KeyA(2), "which **option**?", core.BlockQuestion, agent); err != nil {
		t.Fatal(err)
	}

	lights := map[string]*httptest.ResponseRecorder{
		"queue":     queued,
		"list":      e.do(t, "GET", "/api/v1/repos/"+apptest.RepoA+"/cards", ""),
		"tree":      e.do(t, "GET", "/api/v1/cards/"+apptest.KeyA(1)+"/tree", ""),
		"ancestors": e.do(t, "GET", "/api/v1/cards/"+apptest.KeyA(2)+"/ancestors", ""),
		"move":      e.do(t, "POST", "/api/v1/cards/"+apptest.KeyA(3)+"/move", `{"after":"`+apptest.KeyA(2)+`"}`),
	}
	for what, rec := range lights {
		if body := rec.Body.String(); rec.Code != 200 || strings.Contains(body, `"activity"`) {
			t.Errorf("%s = %d %s, want no activity key", what, rec.Code, body)
		}
	}
	if body := queued.Body.String(); !strings.Contains(body, `"lastQueue":{"at":"`) || !strings.Contains(body, `"actor":{"kind":"human","name":"local"}}`) {
		t.Errorf("queue = %s, want lastQueue by the person", body)
	}
	for _, what := range []string{"list", "tree", "move"} {
		body := lights[what].Body.String()
		if !strings.Contains(body, `"lastQueue":{"at":"`) || !strings.Contains(body, `"actor":{"kind":"agent","name":"claude"},"text":"which **option**?"}`) {
			t.Errorf("%s = %s, want lastQueue and lastBlock with the block text", what, body)
		}
	}
	one := ok[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200)
	if len(one.Activity) == 0 || one.LastQueue == nil || one.LastBlock == nil || one.LastBlock.Text != "which **option**?" {
		t.Errorf("one card: %d events, lastQueue %+v, lastBlock %+v", len(one.Activity), one.LastQueue, one.LastBlock)
	}
	c := ok[core.Card](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/unblock", `{"to":"queued","text":"option A"}`, 200)
	if len(c.Activity) != len(one.Activity)+1 || c.LastBlock != nil || c.LastQueue == nil {
		t.Errorf("unblocked: %d events, lastQueue %+v, lastBlock %+v", len(c.Activity), c.LastQueue, c.LastBlock)
	}
}

func TestRulesAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	if got := ok[core.Rules](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/rules", "", 200); !reflect.DeepEqual(got, core.DefaultRules()) {
		t.Errorf("rules = %+v, want defaults", got)
	}
	type withSources struct {
		Sources    map[string]string `json:"sources"`
		DefaultsBy string            `json:"defaultsBy"`
	}
	if got := ok[withSources](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/rules", "", 200); got.Sources["agents.parallel"] != "built-in" || got.DefaultsBy != "" {
		t.Errorf("rules sources = %+v", got)
	}
	agent := core.Actor{Kind: "agent", Name: "claude-x-1"}
	if _, _, err := e.st.SyncDefaults(context.Background(), apptest.RepoA, []byte("version: 1\nagents:\n  parallel: 5\n"), agent); err != nil {
		t.Fatal(err)
	}
	if got := ok[withSources](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/rules", "", 200); got.Sources["agents.parallel"] != "home" || got.DefaultsBy != "claude-x-1" {
		t.Errorf("rules sources under home defaults = %+v", got)
	}
	e.fail(t, "GET", "/api/v1/repos/00000000/rules", "", "not_found")
	e.fail(t, "GET", "/api/v1/repos/nope/rules", "", "not_found")
}

func TestRunsAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	type runs struct {
		Runs []core.RunReport `json:"runs"`
	}
	if got := ok[runs](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/runs", "", 200); got.Runs == nil || len(got.Runs) != 0 {
		t.Fatalf("runs of a repo without reports = %+v", got)
	}
	e.fail(t, "GET", "/api/v1/repos/00000000/runs", "", "not_found")
	for _, limit := range []string{"x", "0", "101"} {
		e.fail(t, "GET", "/api/v1/repos/"+apptest.RepoA+"/runs?limit="+limit, "", "invalid")
	}
}

func TestOverviewAPI(t *testing.T) {
	e := newAPI(t)
	type overview struct {
		Repos []core.RepoOverview `json:"repos"`
	}
	if got := ok[overview](t, e, "GET", "/api/v1/overview", "", 200); got.Repos == nil || len(got.Repos) != 0 {
		t.Fatalf("overview of an empty board = %+v", got)
	}
	e.seed(t)
	ok[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/empty"}`, 201)
	ok[[]core.Card](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/queue", "{}", 200)
	e.setStatus(t, apptest.KeyA(3), "blocked")
	db, err := sql.Open("sqlite", e.path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO activity (card, at, actor_kind, actor_name, kind, text, from_status, to_status)
		VALUES (?, '2026-12-01T00:00:00Z', 'agent', 'claude', 'block', 'needs a human', 'processing', 'blocked')`, apptest.KeyA(3)); err != nil {
		t.Fatal(err)
	}

	rec := e.do(t, "GET", "/api/v1/overview", "")
	if rec.Code != 200 {
		t.Fatalf("overview = %d %s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Repos []map[string]json.RawMessage `json:"repos"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil || len(raw.Repos) != 3 {
		t.Fatalf("overview body = %s", rec.Body.String())
	}
	for _, r := range raw.Repos {
		for _, k := range []string{"hash", "name", "counts", "blocked"} {
			if _, has := r[k]; !has {
				t.Errorf("repo %s lacks %q", r["hash"], k)
			}
		}
	}
	got := ok[overview](t, e, "GET", "/api/v1/overview", "", 200).Repos
	if got[0].Hash != apptest.RepoA || got[1].Hash != apptest.RepoC || got[2].Hash != apptest.RepoB ||
		got[0].Name != "cmj/cardout" || got[1].Name != "cmj/empty" || got[2].Name != "cmj/wisdom" {
		t.Fatalf("overview repos = %+v", got)
	}
	for i, want := range []map[string]int{
		{"queued": 1, "planning": 0, "processing": 0, "verifying": 0, "blocked": 1},
		{"queued": 0, "planning": 0, "processing": 0, "verifying": 0, "blocked": 0},
		{"queued": 0, "planning": 0, "processing": 0, "verifying": 0, "blocked": 0},
	} {
		if !reflect.DeepEqual(got[i].Counts, want) {
			t.Errorf("%s counts = %v, want %v", got[i].Hash, got[i].Counts, want)
		}
	}
	b := got[0].Blocked
	if len(b) != 1 || b[0].Key != apptest.KeyA(3) || b[0].Subject != "Bug" || b[0].Reason != "needs a human" ||
		b[0].At == nil || *b[0].At != "2026-12-01T00:00:00Z" {
		t.Errorf("blocked = %+v", b)
	}
	if got[1].Blocked == nil || len(got[1].Blocked) != 0 {
		t.Errorf("blocked of a repo without cards = %+v", got[1].Blocked)
	}
}

func TestCardHierarchyAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t) // 1 story ─ 2 task; 3 bug
	if rec := e.do(t, "GET", "/api/v1/cards/"+apptest.KeyA(2), ""); !strings.Contains(rec.Body.String(), `"hierarchyViolation":null`) {
		t.Errorf("card JSON = %s, want hierarchyViolation null", rec.Body.String())
	}
	rec := e.do(t, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"bug","subject":"x","parent":"`+apptest.KeyA(2)+`"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "a bug can sit only beneath a story, not beneath a task") {
		t.Errorf("bug beneath a task = %d %s", rec.Code, rec.Body.String())
	}
	e.fail(t, "PATCH", "/api/v1/cards/"+apptest.KeyA(3), `{"parent":"`+apptest.KeyA(2)+`"}`, "invalid")
	e.fail(t, "PATCH", "/api/v1/cards/"+apptest.KeyA(1), `{"type":"epic"}`, "invalid") // its task may not sit beneath an epic
	if c := ok[core.Card](t, e, "PATCH", "/api/v1/cards/"+apptest.KeyA(3), `{"parent":"`+apptest.KeyA(1)+`"}`, 200); c.Parent == nil || c.HierarchyViolation != nil {
		t.Errorf("bug moved beneath the story = %+v", c)
	}
}

func TestConvertCardAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t) // 1 story ─ 2 task; 3 bug
	url := "/api/v1/cards/" + apptest.KeyA(1) + "/convert"
	plan := ok[core.Conversion](t, e, "POST", url, `{"type":"epic","mode":"wrap","dryRun":true}`, 200)
	if !plan.DryRun || plan.Repo != apptest.RepoA || len(plan.Changes) != 3 {
		t.Fatalf("dry run = %+v", plan)
	}
	if c := ok[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(1), "", 200); c.Type != "story" {
		t.Fatalf("dry run converted %s to %s", apptest.KeyA(1), c.Type)
	}
	rec := e.do(t, "POST", url, `{"type":"epic","mode":"wrap"}`)
	for _, want := range []string{`"created":true`, `"fromType":"story"`, `"toType":"epic"`, `"toParent":"` + apptest.KeyA(4) + `"`, `"fromStatus":"initial"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("conversion = %d %s, want %s", rec.Code, rec.Body.String(), want)
		}
	}
	if c := ok[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200); c.Parent == nil || *c.Parent != apptest.KeyA(4) {
		t.Errorf("task after wrap = %+v", c.Parent)
	}
	e.fail(t, "POST", url, `{"type":"story"}`, "invalid")
	e.fail(t, "POST", url, `{"type":"story","mode":"demote","force":true}`, "invalid")
	e.fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/convert", `{"type":"task"}`, "not_found")
	e.setStatus(t, apptest.KeyA(2), "processing")
	rec = e.do(t, "POST", url, `{"type":"story","mode":"detach"}`)
	if msg := assertError(t, rec, "forbidden"); !strings.Contains(msg, apptest.KeyA(2)) {
		t.Errorf("forbidden message = %q, want %s named", msg, apptest.KeyA(2))
	}
}

func TestCreateCardAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	c := ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"S","parent":"`+apptest.KeyA(1)+`"}`, 201)
	if c.Key != apptest.KeyA(4) || c.Parent == nil || *c.Parent != apptest.KeyA(1) || c.Activity[0].Actor != localActor {
		t.Errorf("created = %+v", c)
	}

	url := "/api/v1/repos/" + apptest.RepoA + "/cards"
	tests := []struct{ name, body, code string }{
		{"bad type", `{"type":"nope","subject":"x"}`, "invalid"},
		{"no subject", `{"type":"task"}`, "invalid"},
		{"cross repo parent", `{"type":"task","subject":"x","parent":"CO-` + apptest.RepoB + `-1"}`, "cross_repo"},
		{"missing parent", `{"type":"task","subject":"x","parent":"CO-` + apptest.RepoA + `-99"}`, "not_found"},
		{"story beneath a story", `{"type":"story","subject":"x","parent":"` + apptest.KeyA(1) + `"}`, "invalid"},
		{"task beneath a task", `{"type":"task","subject":"x","parent":"` + apptest.KeyA(2) + `"}`, "invalid"},
		{"unknown field", `{"type":"task","subject":"x","status":"merged"}`, "invalid"},
		{"malformed json", `{"type":`, "invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { e.fail(t, "POST", url, tt.body, tt.code) })
	}
	e.fail(t, "POST", "/api/v1/repos/00000000/cards", `{"type":"task","subject":"x"}`, "invalid")

	c = ok[core.Card](t, e, "POST", url, `{"type":"task","subject":"For codex","agent":"codex","model":"gpt-5.1-codex"}`, 201)
	if c.Agent == nil || *c.Agent != "codex" || c.Model == nil || *c.Model != "gpt-5.1-codex" {
		t.Errorf("created agent, model = %v, %v", c.Agent, c.Model)
	}
	c = ok[core.Card](t, e, "POST", url, `{"type":"task","subject":"Anyone","agent":"","model":null}`, 201)
	if c.Agent != nil || c.Model != nil {
		t.Errorf("created blank agent, model = %v, %v", c.Agent, c.Model)
	}
	e.fail(t, "POST", url, `{"type":"task","subject":"x","agent":"co dex"}`, "invalid")
	e.fail(t, "POST", url, `{"type":"task","subject":"x","model":"-opus"}`, "invalid")
}

func TestCardReadAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	if c := ok[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200); c.Subject != "Task" || c.AC[0] != "a" {
		t.Errorf("card = %+v", c)
	}
	if got := keys(ok[[]core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2)+"/ancestors", "", 200)); got != apptest.KeyA(1) {
		t.Errorf("ancestors = %s", got)
	}
	n := ok[core.Node](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(1)+"/tree", "", 200)
	if n.Card.Key != apptest.KeyA(1) || len(n.Children) != 1 || n.Children[0].Card.Key != apptest.KeyA(2) {
		t.Errorf("tree = %+v", n)
	}
	for _, p := range []string{"", "/ancestors", "/tree"} {
		e.fail(t, "GET", "/api/v1/cards/CO-"+apptest.RepoA+"-99"+p, "", "not_found")
	}
	e.fail(t, "GET", "/api/v1/nope", "", "not_found")
	e.fail(t, "DELETE", "/api/v1/cards/"+apptest.KeyA(1), "", "not_found")
}

func TestCardShortKeyAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	kb1 := "CO-" + apptest.RepoB + "-1"
	if c := ok[core.Card](t, e, "GET", "/api/v1/cards/CO-2", "", 200); c.Key != apptest.KeyA(2) || c.ShortKey != "CO-2" {
		t.Errorf("GET CO-2 = %s (%s), want %s (CO-2)", c.Key, c.ShortKey, apptest.KeyA(2))
	}
	if c := ok[core.Card](t, e, "GET", "/api/v1/cards/CO-1?repo="+apptest.RepoB, "", 200); c.Key != kb1 {
		t.Errorf("GET CO-1 in %s = %s, want %s", apptest.RepoB, c.Key, kb1)
	}
	if got := keys(ok[[]core.Card](t, e, "GET", "/api/v1/cards/CO-2/ancestors", "", 200)); got != apptest.KeyA(1) {
		t.Errorf("ancestors of CO-2 = %s", got)
	}
	if c := ok[core.Card](t, e, "POST", "/api/v1/cards/CO-1/comments?repo="+apptest.RepoA, `{"text":"hi"}`, 200); c.Key != apptest.KeyA(1) {
		t.Errorf("comment on CO-1 in %s = %s, want %s", apptest.RepoA, c.Key, apptest.KeyA(1))
	}
	msg := assertError(t, e.do(t, "GET", "/api/v1/cards/CO-1", ""), "invalid")
	if !strings.Contains(msg, apptest.KeyA(1)) || !strings.Contains(msg, kb1) {
		t.Errorf("ambiguous CO-1 message = %q, want both keys", msg)
	}
	e.fail(t, "GET", "/api/v1/cards/CO-99", "", "not_found")
}

func TestPatchCardAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	url := "/api/v1/cards/" + apptest.KeyA(2)

	c := ok[core.Card](t, e, "PATCH", url, `{"subject":"New","ac":["x","y"],"parent":null}`, 200)
	if c.Subject != "New" || len(c.AC) != 2 || c.Parent != nil {
		t.Errorf("patched = %+v", c)
	}
	edits := 0
	for _, ev := range c.Activity {
		if ev.Kind == "edit" {
			edits++
		}
	}
	if edits != 3 {
		t.Errorf("edit events = %d, want 3", edits)
	}
	if c := ok[core.Card](t, e, "PATCH", url, `{"parent":"`+apptest.KeyA(1)+`"}`, 200); c.Parent == nil || *c.Parent != apptest.KeyA(1) {
		t.Errorf("reparented = %+v", c)
	}
	if c := ok[core.Card](t, e, "PATCH", url, `{}`, 200); len(c.Activity) != 5 {
		t.Errorf("no-op patch activity = %d, want 5", len(c.Activity))
	}

	pr := "https://github.com/cmj/cardout/pull/7"
	c = ok[core.Card](t, e, "PATCH", url, `{"branch":"feat/x","pr":"`+pr+`"}`, 200)
	if c.Branch == nil || *c.Branch != "feat/x" || c.PR == nil || *c.PR != pr {
		t.Errorf("linked = %+v", c)
	}
	if ev := c.Activity[len(c.Activity)-1]; ev.Kind != "edit" || ev.Text != "Pull request set to "+pr {
		t.Errorf("link event = %+v", ev)
	}
	c = ok[core.Card](t, e, "PATCH", url, `{"branch":null,"pr":null}`, 200)
	if c.Branch != nil || c.PR != nil || len(c.Activity) != 9 {
		t.Errorf("unlinked = %+v", c)
	}

	c = ok[core.Card](t, e, "PATCH", url, `{"agent":"Claude","model":"sonnet"}`, 200)
	if c.Agent == nil || *c.Agent != "claude" || c.Model == nil || *c.Model != "sonnet" {
		t.Errorf("assigned = %+v", c)
	}
	if ev := c.Activity[len(c.Activity)-1]; ev.Kind != "edit" || ev.Text != "Model set to sonnet" {
		t.Errorf("assign event = %+v", ev)
	}
	c = ok[core.Card](t, e, "PATCH", url, `{"agent":null,"model":""}`, 200)
	if c.Agent != nil || c.Model != nil {
		t.Errorf("unassigned = %+v", c)
	}

	tests := []struct{ name, key, body, code string }{
		{"missing card", "CO-" + apptest.RepoA + "-99", `{"subject":"x"}`, "not_found"},
		{"bad agent", apptest.KeyA(2), `{"agent":"1x"}`, "invalid"},
		{"bad model", apptest.KeyA(2), `{"model":"a b"}`, "invalid"},
		{"agent not a string", apptest.KeyA(2), `{"agent":1}`, "invalid"},
		{"bad branch", apptest.KeyA(2), `{"branch":"-x"}`, "invalid"},
		{"empty branch", apptest.KeyA(2), `{"branch":""}`, "invalid"},
		{"branch not a string", apptest.KeyA(2), `{"branch":1}`, "invalid"},
		{"bad pr", apptest.KeyA(2), `{"pr":"ftp://example.com/1"}`, "invalid"},
		{"unknown field", apptest.KeyA(2), `{"status":"merged"}`, "invalid"},
		{"null subject", apptest.KeyA(2), `{"subject":null}`, "invalid"},
		{"wrong case field", apptest.KeyA(2), `{"Subject":"x"}`, "invalid"},
		{"wrong type", apptest.KeyA(2), `{"ac":"x"}`, "invalid"},
		{"malformed json", apptest.KeyA(2), `{"subject":`, "invalid"},
		{"not an object", apptest.KeyA(2), `[]`, "invalid"},
		{"bad type", apptest.KeyA(2), `{"type":"nope"}`, "invalid"},
		{"cycle", apptest.KeyA(1), `{"parent":"` + apptest.KeyA(2) + `"}`, "invalid"},
		{"cross repo", apptest.KeyA(2), `{"parent":"CO-` + apptest.RepoB + `-1"}`, "cross_repo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { e.fail(t, "PATCH", "/api/v1/cards/"+tt.key, tt.body, tt.code) })
	}

	ok[core.Card](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(3)+"/close", `{"text":"done"}`, 200)
	e.fail(t, "PATCH", "/api/v1/cards/"+apptest.KeyA(3), `{"subject":"x"}`, "forbidden")
}

// TestCloseStackedBlockedAPI: the close response is the card plus the keys of the stacked cards
// the close blocked and of those a landed close restarted, an empty list when none.
func TestCloseStackedBlockedAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	base := apptest.KeyA(2)
	if _, err := e.st.StackCard(context.Background(), apptest.KeyA(3), &base, core.Actor{Kind: "human", Name: "local"}); err != nil {
		t.Fatal(err)
	}

	raw := ok[map[string]json.RawMessage](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/close", `{"text":"dropped"}`, 200)
	if string(raw["stackedBlocked"]) != `["`+apptest.KeyA(3)+`"]` || string(raw["stackedRestarted"]) != `[]` {
		t.Fatalf("stackedBlocked = %s, stackedRestarted = %s", raw["stackedBlocked"], raw["stackedRestarted"])
	}
	closed := ok[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200)
	var fields map[string]json.RawMessage
	b, _ := json.Marshal(closed)
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	for k := range fields {
		if _, ok := raw[k]; !ok {
			t.Fatalf("close response lacks card field %q", k)
		}
	}
	if len(raw) != len(fields)+2 || closed.Status != "closed" {
		t.Fatalf("close response fields = %d, card fields = %d", len(raw), len(fields))
	}
	if c := ok[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(3), "", 200); c.Status != "blocked" {
		t.Fatalf("stacked card = %s", c.Status)
	}

	raw = ok[map[string]json.RawMessage](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(3)+"/close", `{"text":"none"}`, 200)
	if string(raw["stackedBlocked"]) != `[]` {
		t.Fatalf("stackedBlocked with no stack = %s", raw["stackedBlocked"])
	}
}

// TestStackedOnAPI: a human sets or clears a card's stackedOn through PATCH, each change one link
// event by the human; a base closed without merging blocks the card base_closed, and clearing the
// stack lets it be unblocked.
func TestStackedOnAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	url := "/api/v1/cards/" + apptest.KeyA(3)

	c := ok[core.Card](t, e, "PATCH", url, `{"stackedOn":"`+strings.ToLower(apptest.KeyA(2))+`"}`, 200)
	if c.StackedOn == nil || *c.StackedOn != apptest.KeyA(2) {
		t.Fatalf("stacked = %v", c.StackedOn)
	}
	if ev := c.Activity[len(c.Activity)-1]; ev.Kind != "link" || ev.Text != "Stacked on "+apptest.KeyA(2) || ev.Actor.Kind != "human" {
		t.Fatalf("stack event = %+v", ev)
	}
	if again := ok[core.Card](t, e, "PATCH", url, `{"stackedOn":"`+apptest.KeyA(2)+`"}`, 200); len(again.Activity) != len(c.Activity) {
		t.Fatalf("same base logged %d events, want %d", len(again.Activity), len(c.Activity))
	}
	e.fail(t, "PATCH", "/api/v1/cards/"+apptest.KeyA(1), `{"stackedOn":"`+apptest.KeyA(3)+`"}`, "invalid") // a goal is never stacked

	ok[core.Card](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/close", `{"text":"dropped"}`, 200)
	if c = ok[core.Card](t, e, "GET", url, "", 200); c.Status != "blocked" || c.BlockCause == nil || *c.BlockCause != core.BlockBaseClosed {
		t.Fatalf("stacked card after its base closed = %s, %v", c.Status, c.BlockCause)
	}
	c = ok[core.Card](t, e, "PATCH", url, `{"stackedOn":null}`, 200)
	if c.StackedOn != nil || c.Status != "blocked" {
		t.Fatalf("cleared = %v, %s", c.StackedOn, c.Status)
	}
	if ev := c.Activity[len(c.Activity)-1]; ev.Kind != "link" || ev.Text != "Stack cleared" || ev.Actor.Kind != "human" {
		t.Fatalf("clear event = %+v", ev)
	}
	if again := ok[core.Card](t, e, "PATCH", url, `{"stackedOn":""}`, 200); len(again.Activity) != len(c.Activity) {
		t.Fatalf("clearing an empty stack logged %d events, want %d", len(again.Activity), len(c.Activity))
	}
	if c = ok[core.Card](t, e, "POST", url+"/unblock", `{"to":"queued","text":"restacked onto main"}`, 200); c.Status != "queued" {
		t.Fatalf("unblocked = %s", c.Status)
	}

	for _, tt := range []struct{ name, key, body, code string }{
		{"itself", apptest.KeyA(3), `{"stackedOn":"` + apptest.KeyA(3) + `"}`, "invalid"},
		{"closed base", apptest.KeyA(3), `{"stackedOn":"` + apptest.KeyA(2) + `"}`, "invalid"},
		{"base not a task", apptest.KeyA(3), `{"stackedOn":"` + apptest.KeyA(1) + `"}`, "invalid"},
		{"cross repo", apptest.KeyA(3), `{"stackedOn":"CO-` + apptest.RepoB + `-1"}`, "cross_repo"},
		{"missing base", apptest.KeyA(3), `{"stackedOn":"CO-` + apptest.RepoA + `-99"}`, "not_found"},
		{"not a string", apptest.KeyA(3), `{"stackedOn":1}`, "invalid"},
	} {
		t.Run(tt.name, func(t *testing.T) { e.fail(t, "PATCH", "/api/v1/cards/"+tt.key, tt.body, tt.code) })
	}
}

func TestDependsOnAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	c := ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"After","dependsOn":["`+apptest.KeyA(2)+`"]}`, 201)
	if !slices.Equal(c.DependsOn, []string{apptest.KeyA(2)}) || !slices.Equal(c.WaitingOn, []string{apptest.KeyA(2)}) {
		t.Fatalf("created = %v, waiting %v", c.DependsOn, c.WaitingOn)
	}
	url := "/api/v1/cards/" + c.Key
	c = ok[core.Card](t, e, "PATCH", url, `{"dependsOn":["`+apptest.KeyA(3)+`","`+apptest.KeyA(2)+`"]}`, 200)
	if !slices.Equal(c.DependsOn, []string{apptest.KeyA(3), apptest.KeyA(2)}) || c.Activity[len(c.Activity)-1].Text != "Depends on "+apptest.KeyA(3)+", "+apptest.KeyA(2) {
		t.Fatalf("patched = %v, %+v", c.DependsOn, c.Activity[len(c.Activity)-1])
	}
	if c = ok[core.Card](t, e, "PATCH", url, `{"dependsOn":[]}`, 200); len(c.DependsOn) != 0 {
		t.Fatalf("cleared = %v", c.DependsOn)
	}
	for _, tt := range []struct{ body, code string }{
		{`{"dependsOn":["` + c.Key + `"]}`, "invalid"},
		{`{"dependsOn":["` + apptest.KeyA(1) + `"]}`, "invalid"},
		{`{"dependsOn":["CO-` + apptest.RepoB + `-1"]}`, "cross_repo"},
		{`{"dependsOn":["CO-` + apptest.RepoA + `-99"]}`, "not_found"},
		{`{"dependsOn":null}`, "invalid"},
		{`{"dependsOn":"x"}`, "invalid"},
	} {
		e.fail(t, "PATCH", url, tt.body, tt.code)
	}
	e.fail(t, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"epic","subject":"E","dependsOn":["`+apptest.KeyA(2)+`"]}`, "invalid")
}

func TestRoutineAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	c := ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"Weekly","routine":true}`, 201)
	if !c.Routine || c.Round != 0 {
		t.Fatalf("created routine = %v, round %d", c.Routine, c.Round)
	}
	url := "/api/v1/cards/" + c.Key
	c = ok[core.Card](t, e, "PATCH", url, `{"routine":false}`, 200)
	if c.Routine || c.Activity[len(c.Activity)-1].Text != "Unmarked routine" {
		t.Fatalf("unmarked = %v, %+v", c.Routine, c.Activity[len(c.Activity)-1])
	}
	if c = ok[core.Card](t, e, "PATCH", url, `{"routine":true}`, 200); !c.Routine {
		t.Fatal("PATCH routine true left it unmarked")
	}
	for _, body := range []string{`{"routine":null}`, `{"routine":"yes"}`, `{"type":"bug"}`} {
		e.fail(t, "PATCH", url, body, "invalid")
	}
	if c = ok[core.Card](t, e, "PATCH", url, `{"type":"bug","routine":false}`, 200); c.Type != "bug" || c.Routine {
		t.Fatalf("type change with unmark = %s, routine %v", c.Type, c.Routine)
	}
	e.fail(t, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"bug","subject":"B","routine":true}`, "invalid")

	// file trees take card_file_tree's roots, routine included
	got := ok[struct {
		Roots []struct {
			Card map[string]any `json:"card"`
		} `json:"roots"`
	}](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(1)+"/tree", `{"roots":[{"type":"task","subject":"weekly","ac":["a"],"routine":true}]}`, 201)
	if c := got.Roots[0].Card; c["routine"] != true || c["round"] != float64(0) {
		t.Fatalf("filed tree routine, round = %v, %v", c["routine"], c["round"])
	}
	e.fail(t, "POST", "/api/v1/cards/"+apptest.KeyA(1)+"/tree", `{"roots":[{"type":"bug","subject":"b","routine":true}]}`, "invalid")
}

func TestMoveAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	url := "/api/v1/cards/" + apptest.KeyA(2) + "/move"
	if got := keys(ok[[]core.Card](t, e, "POST", url, `{"before":"`+apptest.KeyA(3)+`"}`, 200)); got != apptest.KeyA(2)+","+apptest.KeyA(3)+","+apptest.KeyA(1) {
		t.Errorf("after move = %s", got)
	}
	tests := []struct{ name, key, body, code string }{
		{"self", apptest.KeyA(2), `{"after":"` + apptest.KeyA(2) + `"}`, "invalid"},
		{"both", apptest.KeyA(2), `{"before":"` + apptest.KeyA(1) + `","after":"` + apptest.KeyA(3) + `"}`, "invalid"},
		{"neither", apptest.KeyA(2), `{}`, "invalid"},
		{"cross repo", apptest.KeyA(2), `{"before":"CO-` + apptest.RepoB + `-1"}`, "cross_repo"},
		{"missing card", "CO-" + apptest.RepoA + "-99", `{"before":"` + apptest.KeyA(1) + `"}`, "not_found"},
		{"unknown field", apptest.KeyA(2), `{"top":true}`, "invalid"},
		{"wrong case field", apptest.KeyA(2), `{"Before":"` + apptest.KeyA(1) + `"}`, "invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { e.fail(t, "POST", "/api/v1/cards/"+tt.key+"/move", tt.body, tt.code) })
	}
}

func TestCommentCloseUnblockAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	card := func(id int, op string) string { return "/api/v1/cards/" + apptest.KeyA(id) + "/" + op }

	c := ok[core.Card](t, e, "POST", card(1, "comments"), `{"text":"hi"}`, 200)
	if last := c.Activity[len(c.Activity)-1]; last.Kind != "comment" || last.Text != "hi" || last.Actor != localActor {
		t.Errorf("comment event = %+v", last)
	}
	e.fail(t, "POST", card(1, "comments"), `{"text":" "}`, "invalid")
	e.fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/comments", `{"text":"x"}`, "not_found")
	e.fail(t, "POST", card(1, "comments"), `{"body":"x"}`, "invalid")

	e.setStatus(t, apptest.KeyA(2), "verifying")
	if c := ok[core.Card](t, e, "POST", card(2, "close"), `{"text":"no longer needed"}`, 200); c.Status != "closed" {
		t.Errorf("closed status = %s", c.Status)
	}
	e.fail(t, "POST", card(2, "close"), `{"text":"again"}`, "forbidden")
	e.fail(t, "POST", card(3, "close"), `{"text":""}`, "invalid")
	e.fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/close", `{"text":"x"}`, "not_found")

	e.fail(t, "POST", card(3, "unblock"), `{"to":"planning","text":"x"}`, "forbidden")
	e.setStatus(t, apptest.KeyA(3), "blocked")
	e.fail(t, "POST", card(3, "unblock"), `{"to":"merged","text":"x"}`, "invalid")
	if c := ok[core.Card](t, e, "POST", card(3, "unblock"), `{"to":"planning","text":"answered"}`, 200); c.Status != "planning" {
		t.Errorf("unblocked status = %s", c.Status)
	}
	e.fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/unblock", `{"to":"planning","text":"x"}`, "not_found")
}

func TestCloseMergedAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	path := "/api/v1/repos/" + apptest.RepoA + "/merged/close"

	if got := ok[[]core.Card](t, e, "POST", path, `{}`, 200); len(got) != 0 {
		t.Fatalf("nothing merged = %+v", got)
	}
	e.setStatus(t, apptest.KeyA(2), "merged")
	e.setStatus(t, apptest.KeyA(3), "merged")
	e.setStatus(t, "CO-"+apptest.RepoB+"-1", "merged")
	got := ok[[]core.Card](t, e, "POST", path, `{}`, 200)
	// Bug 3 was filed at the top; epic 1 of task 2 waits for its goal verification.
	if keys(got) != apptest.KeyA(3)+","+apptest.KeyA(2) {
		t.Fatalf("closed = %s", keys(got))
	}
	for _, c := range got {
		if c.Activity != nil {
			t.Errorf("%s of a bulk close carries its activity", c.Key)
		}
		c = ok[core.Card](t, e, "GET", "/api/v1/cards/"+c.Key, "", 200)
		if last := c.Activity[len(c.Activity)-1]; c.Status != "closed" || last.Kind != "close" || last.From != "merged" ||
			last.Text != closeMergedText || last.Actor != localActor {
			t.Errorf("%s = %s, last %+v", c.Key, c.Status, last)
		}
	}
	if c := ok[core.Card](t, e, "GET", "/api/v1/cards/CO-"+apptest.RepoB+"-1", "", 200); c.Status != "merged" {
		t.Errorf("other repo's card = %s", c.Status)
	}

	got = ok[[]core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoB+"/merged/close", `{"text":"tidy"}`, 200)
	if keys(got) != "CO-"+apptest.RepoB+"-1" {
		t.Fatalf("closed with text = %+v", got)
	}
	if c := ok[core.Card](t, e, "GET", "/api/v1/cards/CO-"+apptest.RepoB+"-1", "", 200); c.Activity[len(c.Activity)-1].Text != "tidy" {
		t.Fatalf("close event = %+v", c.Activity[len(c.Activity)-1])
	}
	e.fail(t, "POST", path, `{"to":"x"}`, "invalid")
	e.fail(t, "POST", "/api/v1/repos/00000000/merged/close", `{}`, "invalid")

	e.setStatus(t, apptest.KeyA(2), "merged")
	ok[core.Card](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/close", `{"text":"done"}`, 200)
}

func TestQueueUnqueueAPI(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	card := func(id int, op string) string { return "/api/v1/cards/" + apptest.KeyA(id) + "/" + op }

	got := ok[[]core.Card](t, e, "POST", card(1, "queue"), `{}`, 200)
	if keys(got) != apptest.KeyA(2) || got[0].Status != "queued" {
		t.Fatalf("queue epic = %+v", got)
	}
	if q := got[0].LastQueue; got[0].Activity != nil || q == nil || q.Actor != localActor || q.At != got[0].UpdatedAt {
		t.Errorf("queued card: activity %+v, lastQueue %+v", got[0].Activity, q)
	}
	full := func(id int) core.Card { return ok[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(id), "", 200) }
	if c := full(2); c.Activity[len(c.Activity)-1].Kind != "queue" || c.Activity[len(c.Activity)-1].Actor != localActor || *c.LastQueue != *got[0].LastQueue {
		t.Errorf("queue event = %+v, lastQueue %+v", c.Activity[len(c.Activity)-1], c.LastQueue)
	}
	e.fail(t, "POST", card(1, "queue"), `{}`, "invalid")
	e.fail(t, "POST", card(2, "queue"), `{}`, "forbidden")

	got = ok[[]core.Card](t, e, "POST", card(3, "queue"), `{"text":"go"}`, 200)
	if c := full(3); keys(got) != apptest.KeyA(3) || c.Activity[len(c.Activity)-1].Text != "go" {
		t.Fatalf("queue bug = %+v", got)
	}
	queued := *got[0].LastQueue
	got = ok[[]core.Card](t, e, "POST", card(3, "unqueue"), `{"text":"later"}`, 200)
	if keys(got) != apptest.KeyA(3) || got[0].Status != "initial" || got[0].LastQueue == nil || *got[0].LastQueue != queued {
		t.Fatalf("unqueue bug = %+v", got)
	}
	e.fail(t, "POST", card(3, "unqueue"), `{}`, "forbidden")
	e.fail(t, "POST", card(3, "queue"), `{"to":"x"}`, "invalid")
	e.fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/queue", `{}`, "not_found")
	e.fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/unqueue", `{}`, "not_found")
}

// TestFileTreesAPI: POST /cards/:key/tree files a goal's proposed cards as a person, all or none,
// reopens a blocked goal, and queues them only when asked to.
func TestFileTreesAPI(t *testing.T) {
	e := newAPI(t)
	ok[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/cardout"}`, 201)
	ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"epic","subject":"Epic"}`, 201)
	for range 3 {
		ok[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"story","subject":"Story","parent":"`+apptest.KeyA(1)+`"}`, 201)
	}
	path := func(key string) string { return "/api/v1/cards/" + key + "/tree" }
	type filed struct {
		Roots []core.Node `json:"roots"`
	}
	children := func(key string) []core.Node {
		return ok[core.Node](t, e, "GET", path(key), "", 200).Children
	}
	// last is the latest event of c, a card of a filed tree, which carries no activity itself.
	last := func(c core.Card) core.Event {
		full := ok[core.Card](t, e, "GET", "/api/v1/cards/"+c.Key, "", 200)
		return full.Activity[len(full.Activity)-1]
	}
	proposal := `[{"type":"task","subject":"one","summary":"s","ac":["a"]},{"type":"bug","subject":"two","ac":["b"],"depends_on":[]}]`

	// a blocked goal: both cards filed initial by the person, the goal reopened
	e.setStatus(t, apptest.KeyA(2), "blocked")
	got := ok[filed](t, e, "POST", path(apptest.KeyA(2)), `{"roots":`+proposal+`}`, 201)
	if len(got.Roots) != 2 || got.Roots[0].Card.Subject != "one" || got.Roots[1].Card.Type != "bug" {
		t.Fatalf("filed = %+v", got)
	}
	for _, n := range got.Roots {
		if n.Card.Status != "initial" || n.Card.Parent == nil || *n.Card.Parent != apptest.KeyA(2) {
			t.Errorf("filed card = %+v, want initial beneath %s", n.Card, apptest.KeyA(2))
		}
		if ev := ok[core.Card](t, e, "GET", "/api/v1/cards/"+n.Card.Key, "", 200).Activity[0]; n.Card.Activity != nil || ev.Kind != "created" || ev.Actor != localActor {
			t.Errorf("created event = %+v, want one by %+v", ev, localActor)
		}
	}
	if g := ok[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200); g.Status == "blocked" {
		t.Errorf("goal still blocked: %+v", g)
	}

	// queue false files initial too
	got = ok[filed](t, e, "POST", path(apptest.KeyA(3)), `{"roots":`+proposal+`,"queue":false}`, 201)
	for _, n := range got.Roots {
		if n.Card.Status != "initial" || last(n.Card).Kind == "queue" {
			t.Errorf("queue false = %+v", n.Card)
		}
	}

	// queue true: queued, with the person's queue event
	got = ok[filed](t, e, "POST", path(apptest.KeyA(4)), `{"roots":`+proposal+`,"queue":true}`, 201)
	for _, n := range got.Roots {
		if ev := last(n.Card); n.Card.Status != "queued" || ev.Kind != "queue" || ev.Actor != localActor || ev.To != "queued" {
			t.Errorf("queue true = %+v", n.Card)
		}
	}

	// one bad card files none: a bad placement, a missing subject or an unknown dependency
	before := len(children(apptest.KeyA(2)))
	for _, bad := range []string{
		`[{"type":"task","subject":"ok"},{"type":"story","subject":"misplaced"}]`,
		`[{"type":"task","subject":"ok"},{"type":"task","subject":" "}]`,
		`[{"type":"task","subject":"ok"},{"type":"task","subject":"x","depends_on":["CO-` + apptest.RepoA + `-99"]}]`,
		`[{"type":"task","subject":"ok"},{"type":"task","subject":"x","children":[{"type":"task","subject":"y"}]}]`,
		`[{"type":"task","subject":"a","ref":"t1"},{"type":"task","subject":"b","ref":"t1"}]`,
		`[{"type":"task","subject":"a","ref":"1t"}]`,
		`[{"type":"task","subject":"a","ref":"CO-1"}]`,
		`[{"type":"task","subject":"a","depends_on":["t1"]},{"type":"task","subject":"b","ref":"t1"}]`,
		`[{"type":"task","subject":"a","ref":"t1"},{"type":"task","subject":"b","depends_on":["<T1>"]}]`,
	} {
		for _, q := range []string{"false", "true"} {
			rec := e.do(t, "POST", path(apptest.KeyA(2)), `{"roots":`+bad+`,"queue":`+q+`}`)
			if rec.Code < 400 || rec.Code >= 500 {
				t.Errorf("%s = %d %s, want 4xx", bad, rec.Code, rec.Body)
			}
		}
	}
	if n := len(children(apptest.KeyA(2))); n != before {
		t.Errorf("a rejected request filed cards: %d children, want %d", n, before)
	}

	// a ref names a card filed earlier in the same call
	got = ok[filed](t, e, "POST", path(apptest.KeyA(2)), `{"roots":[{"type":"task","subject":"T1","ref":"t1"},{"type":"task","subject":"T2","depends_on":["t1"]}]}`, 201)
	if t1, t2 := got.Roots[0].Card, got.Roots[1].Card; !slices.Equal(t2.DependsOn, []string{t1.Key}) {
		t.Errorf("T2 depends on %v, want [%s]", t2.DependsOn, t1.Key)
	}
	e.fail(t, "POST", path(apptest.KeyA(2)), `{"roots":[{"type":"task","subject":"a","ref":"t1"},{"type":"task","subject":"b","ref":"t1"}]}`, "invalid")
	e.fail(t, "POST", path(apptest.KeyA(2)), `{"roots":[{"type":"task","subject":"b","depends_on":["<T1>"]}]}`, "not_found")

	e.fail(t, "POST", path(apptest.KeyA(2)), `{"roots":[]}`, "invalid")
	e.fail(t, "POST", path(apptest.KeyA(2)), `{}`, "invalid")
	e.fail(t, "POST", path(apptest.KeyA(2)), `{"roots":`+proposal+`,"queue":"yes"}`, "invalid")
	e.fail(t, "POST", path(apptest.KeyA(2)), `{"roots":`+proposal+`,"to":"x"}`, "invalid")
	e.fail(t, "POST", path("CO-"+apptest.RepoA+"-99"), `{"roots":`+proposal+`}`, "not_found")
}

type brokenStore struct{ store.Store }

func (brokenStore) ListRepos(context.Context) ([]core.Repo, error) {
	return nil, errors.New("disk on fire")
}

func TestInternalErrorHidden(t *testing.T) {
	var buf bytes.Buffer
	h := newTestServer(zerolog.New(&buf), brokenStore{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/repos", nil))
	if msg := assertError(t, rec, "internal"); msg != "internal error" {
		t.Errorf("message = %q, want internal error", msg)
	}
	if !strings.Contains(buf.String(), "disk on fire") {
		t.Errorf("log = %s, want the real error", buf.String())
	}
}
