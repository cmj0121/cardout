package mcpapi_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// TestMCPCardIssue checks that card_get and card_wait hand an agent the linked GitHub issue, which its commits
// and pull request then reference, and null for a card with no issue.
func TestMCPCardIssue(t *testing.T) {
	mcpapi.FastWait(t)
	st := apptest.OpenStore(t)
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	ctx := context.Background()
	human := core.Actor{Kind: "human", Name: "local"}
	issue := core.Issue{Number: 12, URL: "https://github.com/octo/issues/issues/12"}
	if _, err := st.ImportIssues(ctx, apptest.RepoA, []core.NewIssue{{Issue: issue, Type: "task", Subject: "linked"}}, human); err != nil {
		t.Fatal(err)
	}
	uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "plain", "ac": []string{"ok"}})
	for _, k := range []string{apptest.KeyA(1), apptest.KeyA(2)} {
		if _, err := st.QueueCard(ctx, k, "", human); err != nil {
			t.Fatal(err)
		}
	}

	raw := func(key string) map[string]any {
		t.Helper()
		res := uitest.CallTool(t, sess, "card_get", map[string]any{"key": key})
		if res.IsError {
			t.Fatalf("card_get %s: %s", key, uitest.ResultText(res))
		}
		return wire(t, res)
	}
	want := map[string]any{"number": float64(12), "url": issue.URL}
	if got := raw(apptest.KeyA(1))["issue"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("card_get linked issue = %#v, want %#v", got, want)
	}
	if got, ok := raw(apptest.KeyA(2))["issue"]; !ok || got != nil {
		t.Fatalf("card_get unlinked issue = %#v (present %v), want null", got, ok)
	}

	cards := uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1}).Cards
	if len(cards) != 2 || cards[0].Key != apptest.KeyA(1) || cards[1].Key != apptest.KeyA(2) {
		t.Fatalf("card_wait = %+v, want %s,%s", cards, apptest.KeyA(1), apptest.KeyA(2))
	}
	if cards[0].Issue == nil || *cards[0].Issue != issue || cards[1].Issue != nil {
		t.Fatalf("card_wait issues = %+v, %+v; want %+v, nil", cards[0].Issue, cards[1].Issue, issue)
	}
}

// An agent's own merged pull request still marks its card merged, and no MCP caller can close it after.
func TestMCPMergedCardStaysForHumans(t *testing.T) {
	st := apptest.OpenStore(t)
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st, server.WithReader(apptest.NewReader())).URL)
	ctx := context.Background()
	k := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude", "key": apptest.KeyA(1)}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "claude", "name": "cardout", "url": "https://example.invalid/cmj/cardout"})
	uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "claude", "repo": apptest.RepoA, "type": "task", "subject": "t", "ac": []string{"a"}})
	if _, err := st.QueueCard(ctx, apptest.KeyA(1), "", reqctx.LocalActor); err != nil {
		t.Fatal(err)
	}
	tok := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", k()).PickToken
	for _, to := range []string{"planning", "processing", "verifying"} {
		uitest.Call[core.Card](t, sess, "card_status", k("pick_token", tok, "to", to, "text", to))
	}
	c := uitest.Call[core.Card](t, sess, "card_pass", k("pick_token", tok, "text", "green"))

	res, err := st.MergeCheck(ctx, apptest.RepoA, core.MergeScan{Landed: []core.Landing{{Key: apptest.KeyA(1), Base: c.VerifyBase}}, Checked: []string{apptest.KeyA(1)}}, core.System)
	if err != nil || !slices.Equal(res.Merged, []string{apptest.KeyA(1)}) {
		t.Fatalf("merge check = %+v, %v", res, err)
	}
	uitest.CallFail(t, sess, "card_close", k("pick_token", tok, "text", "tidy"), "forbidden")
	uitest.CallFail(t, sess, "card_pick", k(), "forbidden")
	if got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": apptest.KeyA(1)}); got.Status != "merged" {
		t.Fatalf("status = %s", got.Status)
	}
	_, err = st.CloseMerged(ctx, apptest.RepoA, "tidy", core.Actor{Kind: "agent", Name: "claude"})
	if core.CodeOf(err) != core.Forbidden {
		t.Fatalf("agent bulk close err = %v", err)
	}
}

func TestMCPCardAgentModel(t *testing.T) {
	mcpapi.FastWait(t)
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude-run-1"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	codex := uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "for codex",
		"ac", []string{"ok"}, "for_agent", "codex", "model", "gpt-5.1-codex"))
	if codex.Agent == nil || *codex.Agent != "codex" || codex.Model == nil || *codex.Model != "gpt-5.1-codex" {
		t.Fatalf("card_file agent, model = %v, %v", codex.Agent, codex.Model)
	}
	plain := uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "anyone", "ac", []string{"ok"}))
	if plain.Agent != nil || plain.Model != nil {
		t.Fatalf("card_file without agent or model = %v, %v", plain.Agent, plain.Model)
	}
	node := uitest.Call[core.Node](t, sess, "card_file_tree", with("repo", apptest.RepoA, "root", map[string]any{
		"type": "story", "subject": "s", "children": []map[string]any{
			{"type": "task", "subject": "for claude", "ac": []string{"ok"}, "for_agent": "claude", "model": "haiku"},
		},
	}))
	if c := node.Children[0].Card; c.Agent == nil || *c.Agent != "claude" || c.Model == nil || *c.Model != "haiku" {
		t.Fatalf("card_file_tree agent, model = %v, %v", c.Agent, c.Model)
	}
	uitest.CallFail(t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "x", "for_agent", "not valid"), "invalid")
	uitest.CallFail(t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "x", "model", "bad model"), "invalid")

	if got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": codex.Key}); got.Agent == nil || *got.Agent != "codex" {
		t.Fatalf("card_get agent = %v", got.Agent)
	}
	listed := uitest.Call[mcpapi.CardListOut](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": "for codex"})
	if len(listed.Cards) != 1 || listed.Cards[0].Model == nil || *listed.Cards[0].Model != "gpt-5.1-codex" {
		t.Fatalf("card_list = %+v", listed.Cards)
	}

	for _, k := range []string{codex.Key, plain.Key, apptest.KeyA(4)} {
		uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", with("key", k))
	}
	wait := func(agent string) []string {
		t.Helper()
		m := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "queued_by": "any"}
		if agent != "" {
			m["agent"] = agent
		}
		var keys []string
		for _, c := range uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", m).Cards {
			keys = append(keys, c.Key)
		}
		return keys
	}
	if got := wait(""); !slices.Equal(got, []string{codex.Key, plain.Key, apptest.KeyA(4)}) {
		t.Fatalf("card_wait without agent = %v", got)
	}
	if got := wait("claude-run-2"); !slices.Equal(got, []string{plain.Key, apptest.KeyA(4)}) {
		t.Fatalf("card_wait for claude = %v", got)
	}
	if got := wait("codex-1"); !slices.Equal(got, []string{codex.Key, plain.Key}) {
		t.Fatalf("card_wait for codex = %v", got)
	}
	uitest.CallFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "agent": strings.Repeat("a", core.MaxAgentName+1)}, "invalid")

	uitest.CallFail(t, sess, "card_pick", with("key", codex.Key), "forbidden")
	uitest.CallFail(t, sess, "card_pick", map[string]any{"agent": "codex-1", "key": codex.Key}, "forbidden")
	uitest.CallFail(t, sess, "card_pick", map[string]any{"agent": "codex-1", "key": codex.Key, "model": "gpt-5.1"}, "forbidden")
	if c := uitest.Call[core.Card](t, sess, "card_pick", map[string]any{"agent": "codex-1", "key": codex.Key, "model": "openai/gpt-5.1-codex"}); c.Pick == nil {
		t.Fatalf("codex pick = %+v", c)
	}
}

func TestMCPCardLinkStackedOn(t *testing.T) {
	mcpapi.FastWait(t)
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

	uitest.CallFail(t, sess, "card_link", link("stacked_on", top.Key), "invalid")
	uitest.CallFail(t, sess, "card_link", link("stacked_on", apptest.KeyA(99)), "not_found")
	uitest.CallFail(t, sess, "card_link", map[string]any{"agent": "other", "key": top.Key, "pick_token": tok, "stacked_on": base.Key}, "forbidden")

	c := uitest.Call[core.Card](t, sess, "card_link", link("stacked_on", base.Key))
	if c.StackedOn == nil || *c.StackedOn != base.Key || c.Activity[len(c.Activity)-1].Text != "Stacked on "+base.Key {
		t.Fatalf("card_link stacked_on = %v, %+v", c.StackedOn, c.Activity[len(c.Activity)-1])
	}
	if c := uitest.Call[core.Card](t, sess, "card_link", link("branch", "feat/top")); c.StackedOn == nil || *c.StackedOn != base.Key {
		t.Fatalf("card_link branch only changed stacked_on to %v", c.StackedOn)
	}
	if got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": top.Key}); got.StackedOn == nil || *got.StackedOn != base.Key {
		t.Fatalf("card_get stackedOn = %v", got.StackedOn)
	}
	listed := uitest.Call[struct {
		Cards []map[string]any `json:"cards"`
	}](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": "top"})
	if len(listed.Cards) != 1 || listed.Cards[0]["stackedOn"] != base.Key {
		t.Fatalf("card_list stackedOn = %+v", listed.Cards)
	}

	c = uitest.Call[core.Card](t, sess, "card_link", link("stacked_on", "", "pr", "https://github.com/cmj/cardout/pull/8"))
	if c.StackedOn != nil || c.PR == nil || c.Branch == nil || *c.Branch != "feat/top" {
		t.Fatalf("card_link clear = %+v", c)
	}
	listed = uitest.Call[struct {
		Cards []map[string]any `json:"cards"`
	}](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": "top"})
	if v, ok := listed.Cards[0]["stackedOn"]; !ok || v != nil {
		t.Fatalf("card_list cleared stackedOn = %v, present %v", v, ok)
	}
}

// TestMCPCardConvert: card_convert takes the REST endpoint's type, mode and dry run; a dry run
// writes nothing and reports what the conversion then does.
func TestMCPCardConvert(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	uitest.Call[core.Node](t, sess, "card_file_tree", with("repo", apptest.RepoA, "root", map[string]any{
		"type": "story", "subject": "story",
		"children": []any{map[string]any{"type": "task", "subject": "child", "ac": []string{"done"}}},
	})) // 1 story ─ 2 task
	conv := func(kv ...any) map[string]any { return with(append([]any{"key", apptest.KeyA(1)}, kv...)...) }

	plan := uitest.Call[core.Conversion](t, sess, "card_convert", conv("type", "epic", "mode", "wrap", "dry_run", true))
	if !plan.DryRun || plan.Repo != apptest.RepoA || plan.Key != apptest.KeyA(1) || len(plan.Changes) != 3 {
		t.Fatalf("dry run = %+v", plan)
	}
	if c := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": apptest.KeyA(1)}); c.Type != "story" {
		t.Fatalf("dry run converted %s to %s", apptest.KeyA(1), c.Type)
	}
	done := uitest.Call[core.Conversion](t, sess, "card_convert", conv("type", "epic", "mode", "wrap"))
	plan.DryRun = false
	if !reflect.DeepEqual(done, plan) {
		t.Fatalf("conversion = %+v, dry run said %+v", done, plan)
	}
	if c := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": apptest.KeyA(2)}); c.Parent == nil || *c.Parent != apptest.KeyA(3) {
		t.Fatalf("task after wrap = %v", c.Parent)
	}
	if c := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": "CO-1"}); c.Type != "epic" ||
		c.Activity[len(c.Activity)-1].Actor.Name != "claude" {
		t.Fatalf("converted card = %s, %+v", c.Type, c.Activity[len(c.Activity)-1])
	}

	uitest.CallFail(t, sess, "card_convert", conv("type", "story"), "invalid")
	uitest.CallFail(t, sess, "card_convert", conv("type", "story", "mode", "wrap"), "invalid")
	uitest.CallFail(t, sess, "card_convert", conv("type", "epic"), "invalid")
	uitest.CallFail(t, sess, "card_convert", map[string]any{"agent": " ", "key": apptest.KeyA(1), "type": "story"}, "invalid")
	uitest.CallFail(t, sess, "card_convert", with("key", apptest.KeyA(99), "type", "task"), "not_found")
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", with("key", apptest.KeyA(2)))
	uitest.Call[mcpapi.PickOut](t, sess, "card_pick", with("key", apptest.KeyA(2)))
	res := uitest.CallTool(t, sess, "card_convert", with("key", apptest.KeyA(3), "type", "task", "mode", "detach", "dry_run", true))
	if !res.IsError || !strings.HasPrefix(uitest.ResultText(res), "forbidden: ") || !strings.Contains(uitest.ResultText(res), apptest.KeyA(2)) {
		t.Fatalf("convert above a picked card = %v %q, want forbidden naming %s", res.IsError, uitest.ResultText(res), apptest.KeyA(2))
	}
}

func TestMCPShortKey(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	kb := func(id int) string { return "CO-" + apptest.RepoB + "-" + fmt.Sprint(id) }
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "A", "url": "https://example.invalid/t/a"})
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "B", "url": "https://example.invalid/t/b"})
	for _, repo := range []string{apptest.RepoA, apptest.RepoA, apptest.RepoB} {
		uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "a", "repo": repo, "type": "task", "subject": "t", "ac": []string{"ok"}})
	}

	got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": "CO-2"})
	if got.Key != apptest.KeyA(2) || got.ShortKey != "CO-2" {
		t.Fatalf("card_get CO-2 = %s (%s), want %s (CO-2)", got.Key, got.ShortKey, apptest.KeyA(2))
	}
	if got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": "CO-1", "repo": apptest.RepoB}); got.Key != kb(1) {
		t.Fatalf("card_get CO-1 in %s = %s, want %s", apptest.RepoB, got.Key, kb(1))
	}
	if got := uitest.Call[core.Node](t, sess, "card_tree", map[string]any{"key": "CO-2"}); got.Card.Key != apptest.KeyA(2) {
		t.Fatalf("card_tree CO-2 = %s, want %s", got.Card.Key, apptest.KeyA(2))
	}
	res := uitest.CallTool(t, sess, "card_get", map[string]any{"key": "CO-1"})
	if text := uitest.ResultText(res); !res.IsError || !strings.HasPrefix(text, "invalid: ") || !strings.Contains(text, apptest.KeyA(1)) || !strings.Contains(text, kb(1)) {
		t.Fatalf("card_get CO-1 = %q, want invalid naming %s and %s", text, apptest.KeyA(1), kb(1))
	}
	uitest.CallFail(t, sess, "card_get", map[string]any{"key": "CO-9"}, "not_found")

	short := map[string]any{"agent": "a", "key": "CO-1", "repo": apptest.RepoA}
	with := func(kv ...any) map[string]any {
		m := map[string]any{}
		for k, v := range short {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	if cards := uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", short).Cards; len(cards) != 1 || cards[0].Key != apptest.KeyA(1) {
		t.Fatalf("card_queue CO-1 = %+v", cards)
	}
	picked := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", short)
	if picked.Key != apptest.KeyA(1) || picked.ShortKey != "CO-1" || picked.PickToken == "" {
		t.Fatalf("card_pick CO-1 = %s (%s), token set %v", picked.Key, picked.ShortKey, picked.PickToken != "")
	}
	tok := picked.PickToken
	uitest.Call[core.Card](t, sess, "card_status", with("pick_token", tok, "to", "planning", "text", "plan"))
	uitest.Call[core.Card](t, sess, "card_comment", with("pick_token", tok, "text", "note"))
	uitest.Call[core.Card](t, sess, "card_renew", with("pick_token", tok))
	if c := uitest.Call[core.Card](t, sess, "card_link", with("pick_token", tok, "branch", "feat/short")); c.Key != apptest.KeyA(1) || c.Branch == nil || *c.Branch != "feat/short" {
		t.Fatalf("card_link CO-1 = %+v", c)
	}
	if c := uitest.Call[core.Card](t, sess, "card_release", with("pick_token", tok)); c.Key != apptest.KeyA(1) || c.Pick != nil {
		t.Fatalf("card_release CO-1 = %+v", c)
	}
	full := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": apptest.KeyA(1)})
	if full.Status != "planning" || full.Activity[len(full.Activity)-1].Kind != "release" {
		t.Fatalf("card %s after short-key holder calls: status %s, activity %+v", apptest.KeyA(1), full.Status, full.Activity)
	}
}

// TestMCPRoutine files routine tasks with card_file and card_file_tree, reads routine and round
// back on every card the tools return, and refuses routine on anything but a task.
func TestMCPRoutine(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude-run-1"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))

	raw := uitest.Call[map[string]any](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "weekly", "ac", []string{"ok"}, "routine", true))
	if raw["routine"] != true || raw["round"] != float64(0) {
		t.Fatalf("card_file routine, round = %v, %v", raw["routine"], raw["round"])
	}
	plain := uitest.Call[map[string]any](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "once", "ac", []string{"ok"}))
	if plain["routine"] != false || plain["round"] != float64(0) {
		t.Fatalf("card_file without routine = %v, %v", plain["routine"], plain["round"])
	}
	key := raw["key"].(string)
	if got := uitest.Call[map[string]any](t, sess, "card_get", map[string]any{"key": key}); got["routine"] != true || got["round"] != float64(0) {
		t.Fatalf("card_get routine, round = %v, %v", got["routine"], got["round"])
	}

	node := uitest.Call[core.Node](t, sess, "card_file_tree", with("repo", apptest.RepoA, "root", map[string]any{
		"type": "epic", "subject": "e", "children": []map[string]any{{
			"type": "story", "subject": "s", "children": []map[string]any{
				{"type": "task", "subject": "routine", "ac": []string{"ok"}, "routine": true},
				{"type": "task", "subject": "plain", "ac": []string{"ok"}},
			},
		}},
	}))
	story := node.Children[0]
	if !story.Children[0].Card.Routine || story.Children[1].Card.Routine || story.Card.Routine {
		t.Fatalf("card_file_tree routine = %v, %v, story %v", story.Children[0].Card.Routine, story.Children[1].Card.Routine, story.Card.Routine)
	}
	tree := uitest.Call[map[string]any](t, sess, "card_tree", map[string]any{"key": story.Children[0].Card.Key})
	if c := tree["card"].(map[string]any); c["routine"] != true || c["round"] != float64(0) {
		t.Fatalf("card_tree routine, round = %v, %v", c["routine"], c["round"])
	}

	uitest.CallFail(t, sess, "card_file", with("repo", apptest.RepoA, "type", "bug", "subject", "b", "routine", true), "invalid")
	uitest.CallFail(t, sess, "card_file_tree", with("repo", apptest.RepoA, "root", map[string]any{
		"type": "story", "subject": "s", "routine": true,
	}), "invalid")
	uitest.CallFail(t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"ok"}, "depends_on", []string{key}), "invalid")
}

// TestMCPCardCommentReply: without a pick_token card_comment is a reply that leaves another agent's
// pick as it is; the holder is told to pass its token, and a closed card takes none.
func TestMCPCardCommentReply(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": "https://example.invalid/t/a"})
	uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "a", "repo": apptest.RepoA, "type": "task", "subject": "t", "ac": []string{"done"}})
	args := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude", "key": apptest.KeyA(1)}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	kind := func(c core.Card) string { return c.Activity[len(c.Activity)-1].Kind }

	if c := uitest.Call[core.Card](t, sess, "card_comment", args("text", "a reply")); kind(c) != "reply" {
		t.Fatalf("reply = %+v", c.Activity)
	}
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", args())
	picked := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", args())
	c := uitest.Call[core.Card](t, sess, "card_comment", args("agent", "other", "pick_token", "", "text", "from outside"))
	if kind(c) != "reply" || !reflect.DeepEqual(c.Pick, picked.Pick) {
		t.Fatalf("reply to a held card = %+v, pick %+v, want %+v", c.Activity, c.Pick, picked.Pick)
	}
	uitest.ToolError(t, sess, "card_comment", args("text", "x"), "forbidden: claude holds "+apptest.KeyA(1)+": comment with its pick_token")
	if c := uitest.Call[core.Card](t, sess, "card_comment", args("pick_token", picked.PickToken, "text", "x")); kind(c) != "comment" {
		t.Errorf("holder's comment = %+v", c.Activity)
	}
	uitest.Call[core.Card](t, sess, "card_close", args("pick_token", picked.PickToken, "text", "wontfix"))
	uitest.CallFail(t, sess, "card_comment", args("agent", "other", "text", "x"), "forbidden")
}
