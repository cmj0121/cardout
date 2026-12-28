package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

func TestCardsListAndCounts(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	base := "/api/v1/repos/" + apptest.RepoA

	if got := keys(uitest.OK[[]core.Card](t, e, "GET", base+"/cards", "", 200)); got != apptest.KeyA(3)+","+apptest.KeyA(1)+","+apptest.KeyA(2) {
		t.Errorf("rank order = %s", got)
	}
	if got := keys(uitest.OK[[]core.Card](t, e, "GET", base+"/cards?type=task&type=bug&status=initial", "", 200)); got != apptest.KeyA(3)+","+apptest.KeyA(2) {
		t.Errorf("filtered = %s", got)
	}
	if got := uitest.OK[map[string]int](t, e, "GET", base+"/counts", "", 200); got["initial"] != 3 {
		t.Errorf("counts = %v, want initial 3", got)
	}

	if got := keys(uitest.OK[[]core.Card](t, e, "GET", base+"/cards?q=tAS", "", 200)); got != apptest.KeyA(2) {
		t.Errorf("q subject = %s", got)
	}
	uitest.OK[core.Card](t, e, "PATCH", "/api/v1/cards/"+apptest.KeyA(3), `{"summary":"Cache miss"}`, 200)
	if got := keys(uitest.OK[[]core.Card](t, e, "GET", base+"/cards?q=cache", "", 200)); got != apptest.KeyA(3) {
		t.Errorf("q summary = %s", got)
	}
	if got := keys(uitest.OK[[]core.Card](t, e, "GET", base+"/cards?q=", "", 200)); got != apptest.KeyA(3)+","+apptest.KeyA(1)+","+apptest.KeyA(2) {
		t.Errorf("empty q = %s", got)
	}
	e.Fail(t, "GET", base+"/cards?q="+strings.Repeat("x", 201), "", "invalid")
	e.Fail(t, "GET", base+"/cards?status=nope", "", "invalid")
	e.Fail(t, "GET", "/api/v1/repos/00000000/cards", "", "invalid")
	e.Fail(t, "GET", "/api/v1/repos/00000000/counts", "", "invalid")
}

// TestCardListShapeAPI: a list, tree or list-returning mutation carries no activity, only the
// lastQueue and lastBlock summaries; one card carries its activity and both summaries.
func TestCardListShapeAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	ctx := context.Background()
	agent := core.Actor{Kind: "agent", Name: "claude"}
	queued := e.Do(t, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/queue", `{}`)
	picked, err := e.St.PickCard(ctx, apptest.KeyA(2), nil, agent)
	if err != nil {
		t.Fatal(err)
	}
	agent.Token = picked.PickToken
	if _, err := e.St.BlockCard(ctx, apptest.KeyA(2), "which **option**?", core.BlockQuestion, agent); err != nil {
		t.Fatal(err)
	}

	lights := map[string]*httptest.ResponseRecorder{
		"queue":     queued,
		"list":      e.Do(t, "GET", "/api/v1/repos/"+apptest.RepoA+"/cards", ""),
		"tree":      e.Do(t, "GET", "/api/v1/cards/"+apptest.KeyA(1)+"/tree", ""),
		"ancestors": e.Do(t, "GET", "/api/v1/cards/"+apptest.KeyA(2)+"/ancestors", ""),
		"move":      e.Do(t, "POST", "/api/v1/cards/"+apptest.KeyA(3)+"/move", `{"after":"`+apptest.KeyA(2)+`"}`),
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
	one := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200)
	if len(one.Activity) == 0 || one.LastQueue == nil || one.LastBlock == nil || one.LastBlock.Text != "which **option**?" {
		t.Errorf("one card: %d events, lastQueue %+v, lastBlock %+v", len(one.Activity), one.LastQueue, one.LastBlock)
	}
	c := uitest.OK[core.Card](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/unblock", `{"to":"queued","text":"option A"}`, 200)
	if len(c.Activity) != len(one.Activity)+1 || c.LastBlock != nil || c.LastQueue == nil {
		t.Errorf("unblocked: %d events, lastQueue %+v, lastBlock %+v", len(c.Activity), c.LastQueue, c.LastBlock)
	}
}

func TestCardHierarchyAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t) // 1 story ─ 2 task; 3 bug
	if rec := e.Do(t, "GET", "/api/v1/cards/"+apptest.KeyA(2), ""); !strings.Contains(rec.Body.String(), `"hierarchyViolation":null`) {
		t.Errorf("card JSON = %s, want hierarchyViolation null", rec.Body.String())
	}
	rec := e.Do(t, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"bug","subject":"x","parent":"`+apptest.KeyA(2)+`"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "a bug can sit only beneath a story, not beneath a task") {
		t.Errorf("bug beneath a task = %d %s", rec.Code, rec.Body.String())
	}
	e.Fail(t, "PATCH", "/api/v1/cards/"+apptest.KeyA(3), `{"parent":"`+apptest.KeyA(2)+`"}`, "invalid")
	e.Fail(t, "PATCH", "/api/v1/cards/"+apptest.KeyA(1), `{"type":"epic"}`, "invalid") // its task may not sit beneath an epic
	if c := uitest.OK[core.Card](t, e, "PATCH", "/api/v1/cards/"+apptest.KeyA(3), `{"parent":"`+apptest.KeyA(1)+`"}`, 200); c.Parent == nil || c.HierarchyViolation != nil {
		t.Errorf("bug moved beneath the story = %+v", c)
	}
}

func TestConvertCardAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t) // 1 story ─ 2 task; 3 bug
	url := "/api/v1/cards/" + apptest.KeyA(1) + "/convert"
	plan := uitest.OK[core.Conversion](t, e, "POST", url, `{"type":"epic","mode":"wrap","dryRun":true}`, 200)
	if !plan.DryRun || plan.Repo != apptest.RepoA || len(plan.Changes) != 3 {
		t.Fatalf("dry run = %+v", plan)
	}
	if c := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(1), "", 200); c.Type != "story" {
		t.Fatalf("dry run converted %s to %s", apptest.KeyA(1), c.Type)
	}
	rec := e.Do(t, "POST", url, `{"type":"epic","mode":"wrap"}`)
	for _, want := range []string{`"created":true`, `"fromType":"story"`, `"toType":"epic"`, `"toParent":"` + apptest.KeyA(4) + `"`, `"fromStatus":"initial"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("conversion = %d %s, want %s", rec.Code, rec.Body.String(), want)
		}
	}
	if c := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200); c.Parent == nil || *c.Parent != apptest.KeyA(4) {
		t.Errorf("task after wrap = %+v", c.Parent)
	}
	e.Fail(t, "POST", url, `{"type":"story"}`, "invalid")
	e.Fail(t, "POST", url, `{"type":"story","mode":"demote","force":true}`, "invalid")
	e.Fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/convert", `{"type":"task"}`, "not_found")
	e.SetStatus(t, apptest.KeyA(2), "processing")
	rec = e.Do(t, "POST", url, `{"type":"story","mode":"detach"}`)
	if msg := uitest.AssertError(t, rec, "forbidden"); !strings.Contains(msg, apptest.KeyA(2)) {
		t.Errorf("forbidden message = %q, want %s named", msg, apptest.KeyA(2))
	}
}

func TestCreateCardAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	c := uitest.OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"S","parent":"`+apptest.KeyA(1)+`"}`, 201)
	if c.Key != apptest.KeyA(4) || c.Parent == nil || *c.Parent != apptest.KeyA(1) || c.Activity[0].Actor != reqctx.LocalActor {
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
		t.Run(tt.name, func(t *testing.T) { e.Fail(t, "POST", url, tt.body, tt.code) })
	}
	e.Fail(t, "POST", "/api/v1/repos/00000000/cards", `{"type":"task","subject":"x"}`, "invalid")

	c = uitest.OK[core.Card](t, e, "POST", url, `{"type":"task","subject":"For codex","agent":"codex","model":"gpt-5.1-codex"}`, 201)
	if c.Agent == nil || *c.Agent != "codex" || c.Model == nil || *c.Model != "gpt-5.1-codex" {
		t.Errorf("created agent, model = %v, %v", c.Agent, c.Model)
	}
	c = uitest.OK[core.Card](t, e, "POST", url, `{"type":"task","subject":"Anyone","agent":"","model":null}`, 201)
	if c.Agent != nil || c.Model != nil {
		t.Errorf("created blank agent, model = %v, %v", c.Agent, c.Model)
	}
	e.Fail(t, "POST", url, `{"type":"task","subject":"x","agent":"co dex"}`, "invalid")
	e.Fail(t, "POST", url, `{"type":"task","subject":"x","model":"-opus"}`, "invalid")
}

// TestCardStepsAPI: filing a card, filing a tree and PATCH take a card's steps, PATCH clears them with null, and
// each refuses an unknown key at any depth.
func TestCardStepsAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	file, card, tree := "/api/v1/repos/"+apptest.RepoA+"/cards", "/api/v1/cards/"+apptest.KeyA(2), "/api/v1/cards/"+apptest.KeyA(1)+"/tree"
	const steps = `{"plan":{"model":"opus"},"verify":{"agent":"Codex","skills":[]}}`
	want := func(c core.Card, text string) {
		t.Helper()
		if got := c.Steps.Text(); got != text {
			t.Errorf("%s steps = %s, want %s", c.Key, got, text)
		}
	}
	want(uitest.OK[core.Card](t, e, "POST", file, `{"type":"task","subject":"x","steps":`+steps+`}`, 201), "plan (opus), verify (codex; no skills)")
	want(uitest.OK[core.Card](t, e, "POST", file, `{"type":"task","subject":"x","steps":null}`, 201), "none")
	filed := uitest.OK[struct {
		Roots []core.Node `json:"roots"`
	}](t, e, "POST", tree, `{"roots":[{"type":"task","subject":"x","steps":`+steps+`}]}`, 201)
	want(filed.Roots[0].Card, "plan (opus), verify (codex; no skills)")

	want(uitest.OK[core.Card](t, e, "PATCH", card, `{"steps":`+steps+`}`, 200), "plan (opus), verify (codex; no skills)")
	want(uitest.OK[core.Card](t, e, "PATCH", card, `{"steps":{"process":{"skills":["wisdom:code"]}}}`, 200), "process (wisdom:code)")
	want(uitest.OK[core.Card](t, e, "PATCH", card, `{"subject":"kept"}`, 200), "process (wisdom:code)")
	want(uitest.OK[core.Card](t, e, "PATCH", card, `{"steps":null}`, 200), "none")

	for bad, msg := range map[string]string{
		`{"land":{"agent":"codex"}}`:    "unknown field land",
		`{"Plan":{"agent":"codex"}}`:    "unknown field Plan",
		`{"plan":{"skill":["a"]}}`:      "invalid plan: unknown field skill",
		`{"plan":{"agent":"1x"}}`:       "steps.plan.agent must start with a letter",
		`{"plan":{"skills":["a","a"]}}`: "steps.plan.skills",
		`["plan"]`:                      "cannot unmarshal array",
	} {
		for _, r := range []struct{ method, path, body string }{
			{"POST", file, `{"type":"task","subject":"x","steps":` + bad + `}`},
			{"PATCH", card, `{"steps":` + bad + `}`},
			{"POST", tree, `{"roots":[{"type":"task","subject":"x","steps":` + bad + `}]}`},
		} {
			if got := uitest.AssertError(t, e.Do(t, r.method, r.path, r.body), "invalid"); !strings.Contains(got, msg) {
				t.Errorf("%s %s %s = %q, want %q", r.method, r.path, bad, got, msg)
			}
		}
	}
}

func TestCardReadAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	if c := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200); c.Subject != "Task" || c.AC[0] != "a" {
		t.Errorf("card = %+v", c)
	}
	if got := keys(uitest.OK[[]core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2)+"/ancestors", "", 200)); got != apptest.KeyA(1) {
		t.Errorf("ancestors = %s", got)
	}
	n := uitest.OK[core.Node](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(1)+"/tree", "", 200)
	if n.Card.Key != apptest.KeyA(1) || len(n.Children) != 1 || n.Children[0].Card.Key != apptest.KeyA(2) {
		t.Errorf("tree = %+v", n)
	}
	for _, p := range []string{"", "/ancestors", "/tree"} {
		e.Fail(t, "GET", "/api/v1/cards/CO-"+apptest.RepoA+"-99"+p, "", "not_found")
	}
	e.Fail(t, "GET", "/api/v1/nope", "", "not_found")
	e.Fail(t, "DELETE", "/api/v1/cards/"+apptest.KeyA(1), "", "not_found")
}

func TestCardShortKeyAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	kb1 := "CO-" + apptest.RepoB + "-1"
	if c := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/CO-2", "", 200); c.Key != apptest.KeyA(2) || c.ShortKey != "CO-2" {
		t.Errorf("GET CO-2 = %s (%s), want %s (CO-2)", c.Key, c.ShortKey, apptest.KeyA(2))
	}
	if c := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/CO-1?repo="+apptest.RepoB, "", 200); c.Key != kb1 {
		t.Errorf("GET CO-1 in %s = %s, want %s", apptest.RepoB, c.Key, kb1)
	}
	if got := keys(uitest.OK[[]core.Card](t, e, "GET", "/api/v1/cards/CO-2/ancestors", "", 200)); got != apptest.KeyA(1) {
		t.Errorf("ancestors of CO-2 = %s", got)
	}
	if c := uitest.OK[core.Card](t, e, "POST", "/api/v1/cards/CO-1/comments?repo="+apptest.RepoA, `{"text":"hi"}`, 200); c.Key != apptest.KeyA(1) {
		t.Errorf("comment on CO-1 in %s = %s, want %s", apptest.RepoA, c.Key, apptest.KeyA(1))
	}
	msg := uitest.AssertError(t, e.Do(t, "GET", "/api/v1/cards/CO-1", ""), "invalid")
	if !strings.Contains(msg, apptest.KeyA(1)) || !strings.Contains(msg, kb1) {
		t.Errorf("ambiguous CO-1 message = %q, want both keys", msg)
	}
	e.Fail(t, "GET", "/api/v1/cards/CO-99", "", "not_found")
}

func TestPatchCardAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	url := "/api/v1/cards/" + apptest.KeyA(2)

	c := uitest.OK[core.Card](t, e, "PATCH", url, `{"subject":"New","ac":["x","y"],"parent":null}`, 200)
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
	if c := uitest.OK[core.Card](t, e, "PATCH", url, `{"parent":"`+apptest.KeyA(1)+`"}`, 200); c.Parent == nil || *c.Parent != apptest.KeyA(1) {
		t.Errorf("reparented = %+v", c)
	}
	if c := uitest.OK[core.Card](t, e, "PATCH", url, `{}`, 200); len(c.Activity) != 5 {
		t.Errorf("no-op patch activity = %d, want 5", len(c.Activity))
	}

	pr := "https://github.com/cmj/cardout/pull/7"
	c = uitest.OK[core.Card](t, e, "PATCH", url, `{"branch":"feat/x","pr":"`+pr+`"}`, 200)
	if c.Branch == nil || *c.Branch != "feat/x" || c.PR == nil || *c.PR != pr {
		t.Errorf("linked = %+v", c)
	}
	if ev := c.Activity[len(c.Activity)-1]; ev.Kind != "edit" || ev.Text != "Pull request set to "+pr {
		t.Errorf("link event = %+v", ev)
	}
	c = uitest.OK[core.Card](t, e, "PATCH", url, `{"branch":null,"pr":null}`, 200)
	if c.Branch != nil || c.PR != nil || len(c.Activity) != 9 {
		t.Errorf("unlinked = %+v", c)
	}

	c = uitest.OK[core.Card](t, e, "PATCH", url, `{"agent":"Claude","model":"sonnet"}`, 200)
	if c.Agent == nil || *c.Agent != "claude" || c.Model == nil || *c.Model != "sonnet" {
		t.Errorf("assigned = %+v", c)
	}
	if ev := c.Activity[len(c.Activity)-1]; ev.Kind != "edit" || ev.Text != "Model set to sonnet" {
		t.Errorf("assign event = %+v", ev)
	}
	c = uitest.OK[core.Card](t, e, "PATCH", url, `{"agent":null,"model":""}`, 200)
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
		t.Run(tt.name, func(t *testing.T) { e.Fail(t, "PATCH", "/api/v1/cards/"+tt.key, tt.body, tt.code) })
	}

	uitest.OK[core.Card](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(3)+"/close", `{"text":"done"}`, 200)
	e.Fail(t, "PATCH", "/api/v1/cards/"+apptest.KeyA(3), `{"subject":"x"}`, "forbidden")
}

func TestMoveAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	url := "/api/v1/cards/" + apptest.KeyA(2) + "/move"
	if got := keys(uitest.OK[[]core.Card](t, e, "POST", url, `{"before":"`+apptest.KeyA(3)+`"}`, 200)); got != apptest.KeyA(2)+","+apptest.KeyA(3)+","+apptest.KeyA(1) {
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
		t.Run(tt.name, func(t *testing.T) { e.Fail(t, "POST", "/api/v1/cards/"+tt.key+"/move", tt.body, tt.code) })
	}
}

func TestCommentCloseUnblockAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	card := func(id int, op string) string { return "/api/v1/cards/" + apptest.KeyA(id) + "/" + op }

	c := uitest.OK[core.Card](t, e, "POST", card(1, "comments"), `{"text":"hi"}`, 200)
	if last := c.Activity[len(c.Activity)-1]; last.Kind != "comment" || last.Text != "hi" || last.Actor != reqctx.LocalActor {
		t.Errorf("comment event = %+v", last)
	}
	e.Fail(t, "POST", card(1, "comments"), `{"text":" "}`, "invalid")
	e.Fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/comments", `{"text":"x"}`, "not_found")
	e.Fail(t, "POST", card(1, "comments"), `{"body":"x"}`, "invalid")

	e.SetStatus(t, apptest.KeyA(2), "verifying")
	if c := uitest.OK[core.Card](t, e, "POST", card(2, "close"), `{"text":"no longer needed"}`, 200); c.Status != "closed" {
		t.Errorf("closed status = %s", c.Status)
	}
	e.Fail(t, "POST", card(2, "close"), `{"text":"again"}`, "forbidden")
	e.Fail(t, "POST", card(3, "close"), `{"text":""}`, "invalid")
	e.Fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/close", `{"text":"x"}`, "not_found")

	e.Fail(t, "POST", card(3, "unblock"), `{"to":"planning","text":"x"}`, "forbidden")
	e.SetStatus(t, apptest.KeyA(3), "blocked")
	e.Fail(t, "POST", card(3, "unblock"), `{"to":"merged","text":"x"}`, "invalid")
	if c := uitest.OK[core.Card](t, e, "POST", card(3, "unblock"), `{"to":"planning","text":"answered"}`, 200); c.Status != "planning" {
		t.Errorf("unblocked status = %s", c.Status)
	}
	e.Fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/unblock", `{"to":"planning","text":"x"}`, "not_found")
}

func TestQueueUnqueueAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	card := func(id int, op string) string { return "/api/v1/cards/" + apptest.KeyA(id) + "/" + op }

	got := uitest.OK[[]core.Card](t, e, "POST", card(1, "queue"), `{}`, 200)
	if keys(got) != apptest.KeyA(2) || got[0].Status != "queued" {
		t.Fatalf("queue epic = %+v", got)
	}
	if q := got[0].LastQueue; got[0].Activity != nil || q == nil || q.Actor != reqctx.LocalActor || q.At != got[0].UpdatedAt {
		t.Errorf("queued card: activity %+v, lastQueue %+v", got[0].Activity, q)
	}
	full := func(id int) core.Card {
		return uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(id), "", 200)
	}
	if c := full(2); c.Activity[len(c.Activity)-1].Kind != "queue" || c.Activity[len(c.Activity)-1].Actor != reqctx.LocalActor || *c.LastQueue != *got[0].LastQueue {
		t.Errorf("queue event = %+v, lastQueue %+v", c.Activity[len(c.Activity)-1], c.LastQueue)
	}
	e.Fail(t, "POST", card(1, "queue"), `{}`, "invalid")
	e.Fail(t, "POST", card(2, "queue"), `{}`, "forbidden")

	got = uitest.OK[[]core.Card](t, e, "POST", card(3, "queue"), `{"text":"go"}`, 200)
	if c := full(3); keys(got) != apptest.KeyA(3) || c.Activity[len(c.Activity)-1].Text != "go" {
		t.Fatalf("queue bug = %+v", got)
	}
	queued := *got[0].LastQueue
	got = uitest.OK[[]core.Card](t, e, "POST", card(3, "unqueue"), `{"text":"later"}`, 200)
	if keys(got) != apptest.KeyA(3) || got[0].Status != "initial" || got[0].LastQueue == nil || *got[0].LastQueue != queued {
		t.Fatalf("unqueue bug = %+v", got)
	}
	e.Fail(t, "POST", card(3, "unqueue"), `{}`, "forbidden")
	e.Fail(t, "POST", card(3, "queue"), `{"to":"x"}`, "invalid")
	e.Fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/queue", `{}`, "not_found")
	e.Fail(t, "POST", "/api/v1/cards/CO-"+apptest.RepoA+"-99/unqueue", `{}`, "not_found")
}

// TestFileTreesAPI: POST /cards/:key/tree files a goal's proposed cards as a person, all or none,
// reopens a blocked goal, and queues them only when asked to.
func TestFileTreesAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://example.invalid/cmj/cardout"}`, 201)
	uitest.OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"epic","subject":"Epic"}`, 201)
	for range 3 {
		uitest.OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"story","subject":"Story","parent":"`+apptest.KeyA(1)+`"}`, 201)
	}
	path := func(key string) string { return "/api/v1/cards/" + key + "/tree" }
	type filed struct {
		Roots []core.Node `json:"roots"`
	}
	children := func(key string) []core.Node {
		return uitest.OK[core.Node](t, e, "GET", path(key), "", 200).Children
	}
	// last is the latest event of c, a card of a filed tree, which carries no activity itself.
	last := func(c core.Card) core.Event {
		full := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+c.Key, "", 200)
		return full.Activity[len(full.Activity)-1]
	}
	proposal := `[{"type":"task","subject":"one","summary":"s","ac":["a"]},{"type":"bug","subject":"two","ac":["b"],"depends_on":[]}]`

	// a blocked goal: both cards filed initial by the person, the goal reopened
	e.SetStatus(t, apptest.KeyA(2), "blocked")
	got := uitest.OK[filed](t, e, "POST", path(apptest.KeyA(2)), `{"roots":`+proposal+`}`, 201)
	if len(got.Roots) != 2 || got.Roots[0].Card.Subject != "one" || got.Roots[1].Card.Type != "bug" {
		t.Fatalf("filed = %+v", got)
	}
	for _, n := range got.Roots {
		if n.Card.Status != "initial" || n.Card.Parent == nil || *n.Card.Parent != apptest.KeyA(2) {
			t.Errorf("filed card = %+v, want initial beneath %s", n.Card, apptest.KeyA(2))
		}
		if ev := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+n.Card.Key, "", 200).Activity[0]; n.Card.Activity != nil || ev.Kind != "created" || ev.Actor != reqctx.LocalActor {
			t.Errorf("created event = %+v, want one by %+v", ev, reqctx.LocalActor)
		}
	}
	if g := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200); g.Status == "blocked" {
		t.Errorf("goal still blocked: %+v", g)
	}

	// queue false files initial too
	got = uitest.OK[filed](t, e, "POST", path(apptest.KeyA(3)), `{"roots":`+proposal+`,"queue":false}`, 201)
	for _, n := range got.Roots {
		if n.Card.Status != "initial" || last(n.Card).Kind == "queue" {
			t.Errorf("queue false = %+v", n.Card)
		}
	}

	// queue true: queued, with the person's queue event
	got = uitest.OK[filed](t, e, "POST", path(apptest.KeyA(4)), `{"roots":`+proposal+`,"queue":true}`, 201)
	for _, n := range got.Roots {
		if ev := last(n.Card); n.Card.Status != "queued" || ev.Kind != "queue" || ev.Actor != reqctx.LocalActor || ev.To != "queued" {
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
			rec := e.Do(t, "POST", path(apptest.KeyA(2)), `{"roots":`+bad+`,"queue":`+q+`}`)
			if rec.Code < 400 || rec.Code >= 500 {
				t.Errorf("%s = %d %s, want 4xx", bad, rec.Code, rec.Body)
			}
		}
	}
	if n := len(children(apptest.KeyA(2))); n != before {
		t.Errorf("a rejected request filed cards: %d children, want %d", n, before)
	}

	// a ref names a card filed earlier in the same call
	got = uitest.OK[filed](t, e, "POST", path(apptest.KeyA(2)), `{"roots":[{"type":"task","subject":"T1","ref":"t1"},{"type":"task","subject":"T2","depends_on":["t1"]}]}`, 201)
	if t1, t2 := got.Roots[0].Card, got.Roots[1].Card; !slices.Equal(t2.DependsOn, []string{t1.Key}) {
		t.Errorf("T2 depends on %v, want [%s]", t2.DependsOn, t1.Key)
	}
	e.Fail(t, "POST", path(apptest.KeyA(2)), `{"roots":[{"type":"task","subject":"a","ref":"t1"},{"type":"task","subject":"b","ref":"t1"}]}`, "invalid")
	e.Fail(t, "POST", path(apptest.KeyA(2)), `{"roots":[{"type":"task","subject":"b","depends_on":["<T1>"]}]}`, "not_found")

	e.Fail(t, "POST", path(apptest.KeyA(2)), `{"roots":[]}`, "invalid")
	e.Fail(t, "POST", path(apptest.KeyA(2)), `{}`, "invalid")
	e.Fail(t, "POST", path(apptest.KeyA(2)), `{"roots":`+proposal+`,"queue":"yes"}`, "invalid")
	e.Fail(t, "POST", path(apptest.KeyA(2)), `{"roots":`+proposal+`,"to":"x"}`, "invalid")
	e.Fail(t, "POST", path("CO-"+apptest.RepoA+"-99"), `{"roots":`+proposal+`}`, "not_found")
}

type brokenStore struct{ store.Store }

func (brokenStore) ListRepos(context.Context) ([]core.Repo, error) {
	return nil, errors.New("disk on fire")
}

// TestCardsTouched: ?touched= lists the named cards with the cards whose listed values follow
// from them, among those the other filters keep; a key that is unknown or another repository's
// names nothing, and more than core.MaxTouched keys are invalid.
func TestCardsTouched(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	base := "/api/v1/repos/" + apptest.RepoA + "/cards"
	other := "CO-" + apptest.RepoB + "-1"
	for query, want := range map[string]string{
		"?touched=" + apptest.KeyA(2):                                                          apptest.KeyA(1) + "," + apptest.KeyA(2),
		"?touched=" + apptest.KeyA(1):                                                          apptest.KeyA(1) + "," + apptest.KeyA(2),
		"?touched=" + apptest.KeyA(2) + "&touched=" + apptest.KeyA(3):                          apptest.KeyA(3) + "," + apptest.KeyA(1) + "," + apptest.KeyA(2),
		"?touched=" + apptest.KeyA(2) + "&touched=" + apptest.KeyA(3) + "&type=bug&type=story": apptest.KeyA(3) + "," + apptest.KeyA(1),
		"?touched=" + apptest.KeyA(2) + "&status=initial&q=tas":                                apptest.KeyA(2),
		"?touched=" + apptest.KeyA(2) + "&status=closed":                                       "",
		"?touched=" + other + "&touched=CO-" + apptest.RepoA + "-99&touched=":                  "",
		"?touched=" + other + "&touched=" + apptest.KeyA(3):                                    apptest.KeyA(3),
	} {
		if got := keys(uitest.OK[[]core.Card](t, e, "GET", base+query, "", 200)); got != want {
			t.Errorf("%s = %q, want %q", query, got, want)
		}
	}
	if body := e.Do(t, "GET", base+"?touched="+other, "").Body.String(); strings.TrimSpace(body) != "[]" {
		t.Errorf("no card = %s, want []", body)
	}
	if body := e.Do(t, "GET", base+"?touched="+apptest.KeyA(2), "").Body.String(); strings.Contains(body, `"activity"`) {
		t.Errorf("touched cards = %s, want the list shape, without activity", body)
	}
	query := "?touched=" + apptest.KeyA(1) + strings.Repeat("&touched=x", core.MaxTouched-1)
	if got := keys(uitest.OK[[]core.Card](t, e, "GET", base+query, "", 200)); got != apptest.KeyA(1)+","+apptest.KeyA(2) {
		t.Errorf("%d keys = %q", core.MaxTouched, got)
	}
	e.Fail(t, "GET", base+query+"&touched=x", "", "invalid")
	e.Fail(t, "GET", base+"?touched="+apptest.KeyA(2)+"&status=nope", "", "invalid")
	e.Fail(t, "GET", "/api/v1/repos/00000000/cards?touched="+apptest.KeyA(2), "", "invalid")
}

// TestCardsListPages: ?limit= cuts the list into pages; a page with more after it names the next
// in X-Next-Cursor and a Link with every query parameter kept, and the body stays an array.
func TestCardsListPages(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	base := "/api/v1/repos/" + apptest.RepoA + "/cards"

	rec := e.Do(t, "GET", base+"?limit=2&type=task&type=bug&type=story", "")
	var first []core.Card
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &first) != nil || keys(first) != apptest.KeyA(3)+","+apptest.KeyA(1) {
		t.Fatalf("first page = %d %s", rec.Code, rec.Body)
	}
	next := rec.Header().Get("X-Next-Cursor")
	if next == "" {
		t.Fatal("no X-Next-Cursor on a page with more after it")
	}
	link := rec.Header().Get("Link")
	want := "<" + base + "?" + url.Values{"cursor": {next}, "limit": {"2"}, "type": {"task", "bug", "story"}}.Encode() + `>; rel="next"`
	if link != want {
		t.Fatalf("Link = %s, want %s", link, want)
	}
	rec = e.Do(t, "GET", strings.TrimSuffix(strings.TrimPrefix(link, "<"), `>; rel="next"`), "")
	var second []core.Card
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &second) != nil || keys(second) != apptest.KeyA(2) {
		t.Fatalf("second page = %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("X-Next-Cursor") != "" || rec.Header().Get("Link") != "" {
		t.Fatalf("last page headers = %v", rec.Header())
	}
	// without a limit a page holds DefaultCardPage cards: these three, and no next page
	rec = e.Do(t, "GET", base, "")
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "[") || rec.Header().Get("X-Next-Cursor") != "" {
		t.Fatalf("whole list = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if got := keys(uitest.OK[[]core.Card](t, e, "GET", base+"?parent="+apptest.KeyA(1), "", 200)); got != apptest.KeyA(2) {
		t.Errorf("parent = %s", got)
	}
	for _, q := range []string{"limit=0", "limit=1001", "limit=x", "cursor=nope", "cursor=" + next + "A"} {
		e.Fail(t, "GET", base+"?"+q, "", "invalid")
	}
}
