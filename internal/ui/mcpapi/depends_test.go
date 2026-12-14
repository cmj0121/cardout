package mcpapi_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// TestMCPDependsOn: A ranks before B but depends on it; the server dispatches B first.
func TestMCPDependsOn(t *testing.T) {
	mcpapi.FastWait(t)
	st := apptest.OpenStore(t)
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st, server.WithReader(apptest.NewReader())).URL)
	const agent = "claude-run-1"
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	b := uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "base", "ac", []string{"ok"}))
	a := uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "after", "ac", []string{"ok"}, "depends_on", []string{b.Key}))
	if !slices.Equal(a.DependsOn, []string{b.Key}) {
		t.Fatalf("card_file depends_on = %v", a.DependsOn)
	}
	uitest.CallFail(t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "x", "depends_on", []string{apptest.KeyA(99)}), "not_found")
	if _, err := st.MoveCard(context.Background(), a.Key, core.Target{Before: b.Key}, core.Actor{Kind: "human", Name: "ada"}); err != nil {
		t.Fatal(err)
	}
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", with("key", a.Key))
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", with("key", b.Key))

	wait := func() []string {
		t.Helper()
		out := uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "queued_by": "any"})
		var keys []string
		for _, c := range out.Cards {
			keys = append(keys, c.Key)
		}
		return keys
	}
	if got := wait(); !slices.Equal(got, []string{b.Key}) {
		t.Fatalf("card_wait = %v, want only %s", got, b.Key)
	}
	uitest.CallFail(t, sess, "card_pick", with("key", a.Key), "forbidden")
	got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": a.Key})
	if got.Rank >= uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": b.Key}).Rank || !slices.Equal(got.WaitingOn, []string{b.Key}) {
		t.Fatalf("card_get = rank %d, waitingOn %v", got.Rank, got.WaitingOn)
	}
	listed := uitest.Call[struct {
		Cards []map[string]any `json:"cards"`
	}](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": "after"})
	if len(listed.Cards) != 1 || fmt.Sprint(listed.Cards[0]["dependsOn"]) != "["+b.Key+"]" || fmt.Sprint(listed.Cards[0]["waitingOn"]) != "["+b.Key+"]" {
		t.Fatalf("card_list = %+v", listed.Cards)
	}

	tok := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", with("key", b.Key)).PickToken
	held := func(kv ...any) map[string]any { return with(append([]any{"key", b.Key, "pick_token", tok}, kv...)...) }
	for _, to := range []string{"planning", "processing", "verifying"} {
		uitest.Call[core.Card](t, sess, "card_status", held("to", to, "text", "go"))
	}
	if got := wait(); got != nil {
		t.Fatalf("card_wait before the pass = %v", got)
	}
	uitest.Call[core.Card](t, sess, "card_pass", held("text", "ok"))
	if got := wait(); !slices.Equal(got, []string{a.Key}) {
		t.Fatalf("card_wait after the pass = %v, want %s", got, a.Key)
	}
	uitest.Call[mcpapi.PickOut](t, sess, "card_pick", with("key", a.Key))
}

// TestMCPDependsOnClosedAfterMerge: a dependency merged, or passed, and then closed frees the card
// waiting on it for card_wait and card_pick; one closed having neither passed nor merged keeps its
// card waiting.
func TestMCPDependsOnClosedAfterMerge(t *testing.T) {
	mcpapi.FastWait(t)
	st := apptest.OpenStore(t)
	ctx := context.Background()
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st, server.WithReader(apptest.NewReader())).URL)
	const agent = "claude-run-1"
	ada := core.Actor{Kind: "human", Name: "ada"}
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	file := func(subject string, deps ...string) core.Card {
		return uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", subject, "ac", []string{"ok"}, "depends_on", deps))
	}
	merged := file("merged base")
	passed := file("passed base")
	dropped := file("dropped base")
	after := file("after merged", merged.Key)
	afterPassed := file("after passed", passed.Key)
	stuck := file("after dropped", dropped.Key)
	for _, c := range []core.Card{merged, passed, after, afterPassed, stuck} {
		uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", with("key", c.Key))
	}

	pass := func(key string) core.Card {
		tok := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", with("key", key)).PickToken
		held := func(kv ...any) map[string]any {
			return with(append([]any{"key", key, "pick_token", tok}, kv...)...)
		}
		for _, to := range []string{"planning", "processing", "verifying"} {
			uitest.Call[core.Card](t, sess, "card_status", held("to", to, "text", "go"))
		}
		return uitest.Call[core.Card](t, sess, "card_pass", held("text", "ok"))
	}
	c := pass(merged.Key)
	pass(passed.Key)
	res, err := st.MergeCheck(ctx, apptest.RepoA, core.MergeScan{Landed: []core.Landing{{Key: merged.Key, Base: c.VerifyBase}}, Checked: []string{merged.Key}}, core.System)
	if err != nil || !slices.Equal(res.Merged, []string{merged.Key}) {
		t.Fatalf("merge check = %+v, %v", res, err)
	}
	if _, err := st.CloseMerged(ctx, apptest.RepoA, "tidy", ada); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{passed.Key, dropped.Key} {
		if _, err := st.CloseCard(ctx, k, "not needed", ada); err != nil {
			t.Fatal(err)
		}
	}

	out := uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "queued_by": "any"})
	var keys []string
	for _, c := range out.Cards {
		keys = append(keys, c.Key)
	}
	if !slices.Equal(keys, []string{after.Key, afterPassed.Key}) {
		t.Fatalf("card_wait = %v, want only %s and %s", keys, after.Key, afterPassed.Key)
	}
	if got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": afterPassed.Key}); len(got.WaitingOn) > 0 || len(got.ClosedDeps) > 0 {
		t.Fatalf("%s: waitingOn = %v, closedDeps = %v", afterPassed.Key, got.WaitingOn, got.ClosedDeps)
	}
	if got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": stuck.Key}); !slices.Equal(got.ClosedDeps, []string{dropped.Key}) {
		t.Fatalf("closedDeps of %s = %v", stuck.Key, got.ClosedDeps)
	}
	uitest.CallFail(t, sess, "card_pick", with("key", stuck.Key), "forbidden")
	uitest.Call[mcpapi.PickOut](t, sess, "card_pick", with("key", after.Key))
	uitest.Call[mcpapi.PickOut](t, sess, "card_pick", with("key", afterPassed.Key))
}

func TestMCPCardLinkDependsOn(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	const agent = "claude-run-1"
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	base := uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "base", "ac", []string{"ok"}))
	top := uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "top", "ac", []string{"ok"}))
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", with("key", top.Key))
	tok := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", with("key", top.Key)).PickToken
	link := func(kv ...any) map[string]any {
		return with(append([]any{"key", top.Key, "pick_token", tok}, kv...)...)
	}
	uitest.CallFail(t, sess, "card_link", link(), "invalid")
	uitest.CallFail(t, sess, "card_link", link("depends_on", []string{top.Key}), "invalid")
	uitest.CallFail(t, sess, "card_link", with("key", top.Key, "pick_token", "nope", "depends_on", []string{base.Key}), "forbidden")
	c := uitest.Call[core.Card](t, sess, "card_link", link("depends_on", []string{base.Key}, "branch", "feat/top"))
	if !slices.Equal(c.DependsOn, []string{base.Key}) || c.Branch == nil || *c.Branch != "feat/top" {
		t.Fatalf("card_link depends_on = %v, branch %v", c.DependsOn, c.Branch)
	}
	if c = uitest.Call[core.Card](t, sess, "card_link", link("branch", "feat/top2")); !slices.Equal(c.DependsOn, []string{base.Key}) {
		t.Fatalf("card_link branch only changed depends_on to %v", c.DependsOn)
	}
	if c = uitest.Call[core.Card](t, sess, "card_link", link("depends_on", []string{})); len(c.DependsOn) != 0 {
		t.Fatalf("card_link clear = %v", c.DependsOn)
	}

	tree := uitest.Call[core.Node](t, sess, "card_file_tree", with("repo", apptest.RepoA, "root", map[string]any{
		"type": "story", "subject": "s", "children": []map[string]any{{"type": "task", "subject": "t", "depends_on": []string{base.Key}}},
	}))
	if !slices.Equal(tree.Children[0].Card.DependsOn, []string{base.Key}) {
		t.Fatalf("card_file_tree depends_on = %v", tree.Children[0].Card.DependsOn)
	}
}
