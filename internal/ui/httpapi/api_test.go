package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

func keys(cards []core.Card) string {
	var out []string
	for _, c := range cards {
		out = append(out, c.Key)
	}
	return strings.Join(out, ",")
}

func TestReposAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	if rec := e.Do(t, "GET", "/api/v1/repos", ""); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("empty list = %d %s, want 200 []", rec.Code, rec.Body.String())
	}

	r := uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"git@github.com:CMJ/CardOut.git","name":" cardout "}`, 201)
	if r.Hash != apptest.RepoA || r.Name != "cardout" || r.NextID != 1 || r.URL == nil || *r.URL != "https://github.com/cmj/cardout" || r.HasToken || r.ReadStatus != "ok" ||
		r.DefaultBranch == nil || *r.DefaultBranch != "main" {
		t.Errorf("created = %+v", r)
	}
	gen := uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/gen"}`, 201)
	if !regexp.MustCompile(`^[0-9A-F]{8}$`).MatchString(gen.Hash) {
		t.Errorf("generated hash = %q", gen.Hash)
	}
	if got := uitest.OK[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200); len(got) != 2 {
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
		{"too large", `{"name":"` + strings.Repeat("x", 1<<20) + `"}`, "invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { e.Fail(t, "POST", "/api/v1/repos", tt.body, tt.code) })
	}
}

func TestRulesAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	if got := uitest.OK[core.Rules](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/rules", "", 200); !reflect.DeepEqual(got, core.DefaultRules()) {
		t.Errorf("rules = %+v, want defaults", got)
	}
	type withSources struct {
		Sources    map[string]string `json:"sources"`
		DefaultsBy string            `json:"defaultsBy"`
	}
	if got := uitest.OK[withSources](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/rules", "", 200); got.Sources["agents.parallel"] != "built-in" || got.DefaultsBy != "" {
		t.Errorf("rules sources = %+v", got)
	}
	agent := core.Actor{Kind: "agent", Name: "claude-x-1"}
	if _, _, err := e.St.SyncDefaults(context.Background(), apptest.RepoA, []byte("version: 1\nagents:\n  parallel: 5\n"), agent); err != nil {
		t.Fatal(err)
	}
	if got := uitest.OK[withSources](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/rules", "", 200); got.Sources["agents.parallel"] != "home" || got.DefaultsBy != "claude-x-1" {
		t.Errorf("rules sources under home defaults = %+v", got)
	}
	e.Fail(t, "GET", "/api/v1/repos/00000000/rules", "", "not_found")
	e.Fail(t, "GET", "/api/v1/repos/nope/rules", "", "not_found")
}

func TestRunsAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	type runs struct {
		Runs []core.RunReport `json:"runs"`
	}
	if got := uitest.OK[runs](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/runs", "", 200); got.Runs == nil || len(got.Runs) != 0 {
		t.Fatalf("runs of a repo without reports = %+v", got)
	}
	e.Fail(t, "GET", "/api/v1/repos/00000000/runs", "", "not_found")
	for _, limit := range []string{"x", "0", "101"} {
		e.Fail(t, "GET", "/api/v1/repos/"+apptest.RepoA+"/runs?limit="+limit, "", "invalid")
	}
}

func TestOverviewAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	type overview struct {
		Repos []core.RepoOverview `json:"repos"`
	}
	if got := uitest.OK[overview](t, e, "GET", "/api/v1/overview", "", 200); got.Repos == nil || len(got.Repos) != 0 {
		t.Fatalf("overview of an empty board = %+v", got)
	}
	e.Seed(t)
	uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/empty"}`, 201)
	uitest.OK[[]core.Card](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/queue", "{}", 200)
	e.SetStatus(t, apptest.KeyA(3), "blocked")
	db, err := sql.Open("sqlite", e.Path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO activity (card, at, actor_kind, actor_name, kind, text, from_status, to_status)
		VALUES (?, '2026-12-01T00:00:00Z', 'agent', 'claude', 'block', 'needs a human', 'processing', 'blocked')`, apptest.KeyA(3)); err != nil {
		t.Fatal(err)
	}

	rec := e.Do(t, "GET", "/api/v1/overview", "")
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
	got := uitest.OK[overview](t, e, "GET", "/api/v1/overview", "", 200).Repos
	if got[0].Hash != apptest.RepoA || got[1].Hash != apptest.RepoC || got[2].Hash != apptest.RepoB ||
		got[0].Name != "cmj/cardout" || got[1].Name != "cmj/empty" || got[2].Name != "cmj/wisdom" {
		t.Fatalf("overview repos = %+v", got)
	}
	for i, want := range []map[string]int{
		{"initial": 0, "queued": 1, "planning": 0, "processing": 0, "verifying": 0, "merged": 0, "blocked": 1},
		{"initial": 0, "queued": 0, "planning": 0, "processing": 0, "verifying": 0, "merged": 0, "blocked": 0},
		{"initial": 1, "queued": 0, "planning": 0, "processing": 0, "verifying": 0, "merged": 0, "blocked": 0},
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

func TestInternalErrorHidden(t *testing.T) {
	var buf bytes.Buffer
	h := uitest.NewServer(zerolog.New(&buf), brokenStore{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/repos", nil))
	if msg := uitest.AssertError(t, rec, "internal"); msg != "internal error" {
		t.Errorf("message = %q, want internal error", msg)
	}
	if !strings.Contains(buf.String(), "disk on fire") {
		t.Errorf("log = %s, want the real error", buf.String())
	}
}
