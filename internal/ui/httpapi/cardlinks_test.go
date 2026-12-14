package httpapi_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/httpapi"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// TestCloseStackedBlockedAPI: the close response is the card plus the keys of the stacked cards
// the close blocked and of those a landed close restarted, an empty list when none.
func TestCloseStackedBlockedAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	base := apptest.KeyA(2)
	if _, err := e.St.StackCard(context.Background(), apptest.KeyA(3), &base, core.Actor{Kind: "human", Name: "local"}); err != nil {
		t.Fatal(err)
	}

	raw := uitest.OK[map[string]json.RawMessage](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/close", `{"text":"dropped"}`, 200)
	if string(raw["stackedBlocked"]) != `["`+apptest.KeyA(3)+`"]` || string(raw["stackedRestarted"]) != `[]` {
		t.Fatalf("stackedBlocked = %s, stackedRestarted = %s", raw["stackedBlocked"], raw["stackedRestarted"])
	}
	closed := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200)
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
	if c := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(3), "", 200); c.Status != "blocked" {
		t.Fatalf("stacked card = %s", c.Status)
	}

	raw = uitest.OK[map[string]json.RawMessage](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(3)+"/close", `{"text":"none"}`, 200)
	if string(raw["stackedBlocked"]) != `[]` {
		t.Fatalf("stackedBlocked with no stack = %s", raw["stackedBlocked"])
	}
}

// TestStackedOnAPI: a human sets or clears a card's stackedOn through PATCH, each change one link
// event by the human; a base closed without merging blocks the card base_closed, and clearing the
// stack lets it be unblocked.
func TestStackedOnAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	url := "/api/v1/cards/" + apptest.KeyA(3)

	c := uitest.OK[core.Card](t, e, "PATCH", url, `{"stackedOn":"`+strings.ToLower(apptest.KeyA(2))+`"}`, 200)
	if c.StackedOn == nil || *c.StackedOn != apptest.KeyA(2) {
		t.Fatalf("stacked = %v", c.StackedOn)
	}
	if ev := c.Activity[len(c.Activity)-1]; ev.Kind != "link" || ev.Text != "Stacked on "+apptest.KeyA(2) || ev.Actor.Kind != "human" {
		t.Fatalf("stack event = %+v", ev)
	}
	if again := uitest.OK[core.Card](t, e, "PATCH", url, `{"stackedOn":"`+apptest.KeyA(2)+`"}`, 200); len(again.Activity) != len(c.Activity) {
		t.Fatalf("same base logged %d events, want %d", len(again.Activity), len(c.Activity))
	}
	e.Fail(t, "PATCH", "/api/v1/cards/"+apptest.KeyA(1), `{"stackedOn":"`+apptest.KeyA(3)+`"}`, "invalid") // a goal is never stacked

	uitest.OK[core.Card](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/close", `{"text":"dropped"}`, 200)
	if c = uitest.OK[core.Card](t, e, "GET", url, "", 200); c.Status != "blocked" || c.BlockCause == nil || *c.BlockCause != core.BlockBaseClosed {
		t.Fatalf("stacked card after its base closed = %s, %v", c.Status, c.BlockCause)
	}
	c = uitest.OK[core.Card](t, e, "PATCH", url, `{"stackedOn":null}`, 200)
	if c.StackedOn != nil || c.Status != "blocked" {
		t.Fatalf("cleared = %v, %s", c.StackedOn, c.Status)
	}
	if ev := c.Activity[len(c.Activity)-1]; ev.Kind != "link" || ev.Text != "Stack cleared" || ev.Actor.Kind != "human" {
		t.Fatalf("clear event = %+v", ev)
	}
	if again := uitest.OK[core.Card](t, e, "PATCH", url, `{"stackedOn":""}`, 200); len(again.Activity) != len(c.Activity) {
		t.Fatalf("clearing an empty stack logged %d events, want %d", len(again.Activity), len(c.Activity))
	}
	if c = uitest.OK[core.Card](t, e, "POST", url+"/unblock", `{"to":"queued","text":"restacked onto main"}`, 200); c.Status != "queued" {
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
		t.Run(tt.name, func(t *testing.T) { e.Fail(t, "PATCH", "/api/v1/cards/"+tt.key, tt.body, tt.code) })
	}
}

func TestDependsOnAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	c := uitest.OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"After","dependsOn":["`+apptest.KeyA(2)+`"]}`, 201)
	if !slices.Equal(c.DependsOn, []string{apptest.KeyA(2)}) || !slices.Equal(c.WaitingOn, []string{apptest.KeyA(2)}) {
		t.Fatalf("created = %v, waiting %v", c.DependsOn, c.WaitingOn)
	}
	url := "/api/v1/cards/" + c.Key
	c = uitest.OK[core.Card](t, e, "PATCH", url, `{"dependsOn":["`+apptest.KeyA(3)+`","`+apptest.KeyA(2)+`"]}`, 200)
	if !slices.Equal(c.DependsOn, []string{apptest.KeyA(3), apptest.KeyA(2)}) || c.Activity[len(c.Activity)-1].Text != "Depends on "+apptest.KeyA(3)+", "+apptest.KeyA(2) {
		t.Fatalf("patched = %v, %+v", c.DependsOn, c.Activity[len(c.Activity)-1])
	}
	if c = uitest.OK[core.Card](t, e, "PATCH", url, `{"dependsOn":[]}`, 200); len(c.DependsOn) != 0 {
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
		e.Fail(t, "PATCH", url, tt.body, tt.code)
	}
	e.Fail(t, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"epic","subject":"E","dependsOn":["`+apptest.KeyA(2)+`"]}`, "invalid")
}

func TestRoutineAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	c := uitest.OK[core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"Weekly","routine":true}`, 201)
	if !c.Routine || c.Round != 0 {
		t.Fatalf("created routine = %v, round %d", c.Routine, c.Round)
	}
	url := "/api/v1/cards/" + c.Key
	c = uitest.OK[core.Card](t, e, "PATCH", url, `{"routine":false}`, 200)
	if c.Routine || c.Activity[len(c.Activity)-1].Text != "Unmarked routine" {
		t.Fatalf("unmarked = %v, %+v", c.Routine, c.Activity[len(c.Activity)-1])
	}
	if c = uitest.OK[core.Card](t, e, "PATCH", url, `{"routine":true}`, 200); !c.Routine {
		t.Fatal("PATCH routine true left it unmarked")
	}
	for _, body := range []string{`{"routine":null}`, `{"routine":"yes"}`, `{"type":"bug"}`} {
		e.Fail(t, "PATCH", url, body, "invalid")
	}
	if c = uitest.OK[core.Card](t, e, "PATCH", url, `{"type":"bug","routine":false}`, 200); c.Type != "bug" || c.Routine {
		t.Fatalf("type change with unmark = %s, routine %v", c.Type, c.Routine)
	}
	e.Fail(t, "POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"bug","subject":"B","routine":true}`, "invalid")

	// file trees take card_file_tree's roots, routine included
	got := uitest.OK[struct {
		Roots []struct {
			Card map[string]any `json:"card"`
		} `json:"roots"`
	}](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(1)+"/tree", `{"roots":[{"type":"task","subject":"weekly","ac":["a"],"routine":true}]}`, 201)
	if c := got.Roots[0].Card; c["routine"] != true || c["round"] != float64(0) {
		t.Fatalf("filed tree routine, round = %v, %v", c["routine"], c["round"])
	}
	e.Fail(t, "POST", "/api/v1/cards/"+apptest.KeyA(1)+"/tree", `{"roots":[{"type":"bug","subject":"b","routine":true}]}`, "invalid")
}

func TestCloseMergedAPI(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	path := "/api/v1/repos/" + apptest.RepoA + "/merged/close"

	if got := uitest.OK[[]core.Card](t, e, "POST", path, `{}`, 200); len(got) != 0 {
		t.Fatalf("nothing merged = %+v", got)
	}
	e.SetStatus(t, apptest.KeyA(2), "merged")
	e.SetStatus(t, apptest.KeyA(3), "merged")
	e.SetStatus(t, "CO-"+apptest.RepoB+"-1", "merged")
	got := uitest.OK[[]core.Card](t, e, "POST", path, `{}`, 200)
	// Bug 3 was filed at the top; epic 1 of task 2 waits for its goal verification.
	if keys(got) != apptest.KeyA(3)+","+apptest.KeyA(2) {
		t.Fatalf("closed = %s", keys(got))
	}
	for _, c := range got {
		if c.Activity != nil {
			t.Errorf("%s of a bulk close carries its activity", c.Key)
		}
		c = uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/"+c.Key, "", 200)
		if last := c.Activity[len(c.Activity)-1]; c.Status != "closed" || last.Kind != "close" || last.From != "merged" ||
			last.Text != httpapi.CloseMergedText || last.Actor != reqctx.LocalActor {
			t.Errorf("%s = %s, last %+v", c.Key, c.Status, last)
		}
	}
	if c := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/CO-"+apptest.RepoB+"-1", "", 200); c.Status != "merged" {
		t.Errorf("other repo's card = %s", c.Status)
	}

	got = uitest.OK[[]core.Card](t, e, "POST", "/api/v1/repos/"+apptest.RepoB+"/merged/close", `{"text":"tidy"}`, 200)
	if keys(got) != "CO-"+apptest.RepoB+"-1" {
		t.Fatalf("closed with text = %+v", got)
	}
	if c := uitest.OK[core.Card](t, e, "GET", "/api/v1/cards/CO-"+apptest.RepoB+"-1", "", 200); c.Activity[len(c.Activity)-1].Text != "tidy" {
		t.Fatalf("close event = %+v", c.Activity[len(c.Activity)-1])
	}
	e.Fail(t, "POST", path, `{"to":"x"}`, "invalid")
	e.Fail(t, "POST", "/api/v1/repos/00000000/merged/close", `{}`, "invalid")

	e.SetStatus(t, apptest.KeyA(2), "merged")
	uitest.OK[core.Card](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(2)+"/close", `{"text":"done"}`, 200)
}
