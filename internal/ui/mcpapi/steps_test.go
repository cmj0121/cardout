package mcpapi_test

import (
	"context"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/mcpapi"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// TestMCPCardThroughSteps works a card through three agents: each sees it in card_wait and picks it only in its
// own step, reports the step's skills, and loses it with the move into the next agent's step.
func TestMCPCardThroughSteps(t *testing.T) {
	mcpapi.FastWait(t)
	st := apptest.OpenStore(t)
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "bot", "repo": apptest.RepoA, "rules_yaml": `version: 1
agents:
  steps:
    plan:
      agent: claude
      model: opus
    process:
      agent: cursor
      skills: [wisdom:code, wisdom:commit]
    verify:
      agent: codex
      skills: [wisdom:review]
`})
	card, open := apptest.KeyA(1), apptest.KeyA(2)
	uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "steps", "ac": []string{"ok"}})
	// one for all three agents, so no card_wait below runs into its timeout
	uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "any", "ac": []string{"ok"}, "for_agent": "c"})
	for _, key := range []string{card, open} {
		if _, err := st.QueueCard(context.Background(), key, "", reqctx.LocalActor); err != nil {
			t.Fatal(err)
		}
	}
	models := map[string]string{"claude": "claude-opus-5-5", "cursor": "sonnet", "codex": "gpt-5"}
	offered := func(agent, model string) bool {
		t.Helper()
		in := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "agent": agent}
		if model != "" {
			in["model"] = model
		}
		out := uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", in)
		for _, c := range out.Cards {
			if c.Key == card {
				return true
			}
		}
		return false
	}
	tokens := map[string]string{}
	with := func(agent string, kv ...any) map[string]any {
		m := map[string]any{"agent": agent, "key": card, "pick_token": tokens[agent]}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	// pick has agent take the card, which is offered to it alone.
	pick := func(agent string) {
		t.Helper()
		for other, model := range models {
			if got := offered(other, model); got != (other == agent) {
				t.Fatalf("card_wait offers the card to %s: %v, while it is for %s", other, got, agent)
			}
			if other != agent {
				uitest.CallFail(t, sess, "card_pick", map[string]any{"agent": other, "key": card, "model": model}, "forbidden")
			}
		}
		tokens[agent] = uitest.Call[mcpapi.PickOut](t, sess, "card_pick", map[string]any{"agent": agent, "key": card, "model": models[agent]}).PickToken
	}
	move := func(tool string, handedOver bool, in map[string]any) {
		t.Helper()
		if c := uitest.Call[core.Card](t, sess, tool, in); c.HandedOver != handedOver || (c.Pick == nil) != handedOver {
			t.Fatalf("%s = %s, handedOver %v, pick %+v; want handedOver %v", tool, c.Status, c.HandedOver, c.Pick, handedOver)
		}
	}

	if offered("claude", "claude-sonnet-5") || !offered("claude", "") {
		t.Fatal("card_wait must filter by the step's model, and only when given one")
	}
	pick("claude")
	move("card_status", false, with("claude", "to", "planning", "text", "planning"))
	move("card_status", true, with("claude", "to", "processing", "text", "planned"))
	uitest.CallFail(t, sess, "card_comment", with("claude", "text", "too late"), "forbidden")

	pick("cursor")
	uitest.ToolError(t, sess, "card_status", with("cursor", "to", "verifying", "text", "built", "skills", []string{"wisdom:code"}),
		"invalid: "+card+" cannot leave its process step: skills not reported: wisdom:commit; run them and name them in skills "+
			"(update the CardOut skill if yours does not report them)")
	built := with("cursor", "to", "verifying", "text", "built", "skills", []string{"wisdom:code", "wisdom:commit"})
	uitest.ToolError(t, sess, "card_status", built, "invalid: "+card+" has no branch to hand over: push it and record it with card_link first")
	uitest.Call[core.Card](t, sess, "card_link", with("cursor", "branch", "feat/x"))
	move("card_status", true, built)

	pick("codex")
	uitest.CallFail(t, sess, "card_status", with("codex", "to", "processing", "text", "x", "changes_requested", true, "skills", []string{"wisdom:review"}), "invalid")
	move("card_fail", true, with("codex", "text", "red"))

	pick("cursor")
	built["pick_token"] = tokens["cursor"]
	move("card_status", true, built)

	pick("codex")
	uitest.CallFail(t, sess, "card_pass", with("codex", "text", "green"), "invalid")
	move("card_pass", false, with("codex", "text", "green", "skills", []string{"wisdom:review"}))
	if c := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": card}); c.PassedAt == nil || c.Step != nil {
		t.Fatalf("passed at %v in step %+v, want passed in no step", c.PassedAt, c.Step)
	}
}

// TestMCPFileCardSteps: card_file and card_file_tree take a card's own steps, which its step then follows, and
// refuse a bad one.
func TestMCPFileCardSteps(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	steps := map[string]any{"plan": map[string]any{"model": "opus", "skills": []string{"wisdom:architecture"}}, "verify": map[string]any{"agent": "codex", "skills": []string{}}}
	const want = "plan (opus; wisdom:architecture), verify (codex; no skills)"
	file := func(steps any) map[string]any {
		return map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "t", "ac": []string{"ok"}, "steps": steps}
	}
	c := uitest.Call[core.Card](t, sess, "card_file", file(steps))
	if c.Steps.Text() != want {
		t.Fatalf("card_file steps = %s, want %s", c.Steps.Text(), want)
	}
	if c = uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", map[string]any{"agent": "bot", "key": c.Key}).Cards[0]; c.Step == nil ||
		c.Step.Source != core.PairFromStep || core.Deref(c.Step.Model) != "opus" || !c.Step.Enforced {
		t.Fatalf("queued step = %+v, want the card's own plan step", c.Step)
	}
	node := uitest.Call[core.Node](t, sess, "card_file_tree", map[string]any{"agent": "bot", "repo": apptest.RepoA, "root": map[string]any{
		"type": "story", "subject": "s", "children": []any{map[string]any{"type": "task", "subject": "t", "steps": steps}},
	}})
	if got := node.Children[0].Card.Steps.Text(); got != want {
		t.Fatalf("card_file_tree steps = %s, want %s", got, want)
	}
	uitest.CallFail(t, sess, "card_file", file(map[string]any{"plan": map[string]any{"model": "bad model"}}), "invalid")
	if res := uitest.CallTool(t, sess, "card_file", file(map[string]any{"land": map[string]any{"agent": "codex"}})); !res.IsError {
		t.Fatal("card_file took an unknown step")
	}
}

// TestMCPCardWaitStepFallback: under repository steps for codex, card_wait offers a verifying goal and an empty goal
// to codex alone, and a passed card, which is in no step, by its own agent and model.
func TestMCPCardWaitStepFallback(t *testing.T) {
	mcpapi.FastWait(t)
	st := apptest.OpenStore(t)
	ctx := context.Background()
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "bot", "repo": apptest.RepoA,
		"rules_yaml": "version: 1\nagents:\n  steps:\n    plan:\n      agent: codex\n    verify:\n      agent: codex\n"})
	file := func(root map[string]any) core.Node {
		t.Helper()
		n := uitest.Call[core.Node](t, sess, "card_file_tree", map[string]any{"agent": "bot", "repo": apptest.RepoA, "root": root})
		if _, err := st.QueueCard(ctx, n.Card.Key, "", reqctx.LocalActor); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// pass works a card up to its pass and gives it back
	pass := func(agent, key string) {
		t.Helper()
		in := map[string]any{"agent": agent, "key": key, "model": "claude-sonnet-5"}
		tok := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", in).PickToken
		for _, to := range []string{"planning", "processing", "verifying"} {
			uitest.Call[core.Card](t, sess, "card_status", map[string]any{"agent": agent, "key": key, "pick_token": tok, "to": to, "text": to})
		}
		uitest.Call[core.Card](t, sess, "card_pass", map[string]any{"agent": agent, "key": key, "pick_token": tok, "text": "green"})
		uitest.Call[core.Card](t, sess, "card_release", map[string]any{"agent": agent, "key": key, "pick_token": tok})
	}

	anyone := file(map[string]any{"type": "task", "subject": "passed, for anyone", "ac": []string{"ok"}}).Card.Key
	pass("codex", anyone)
	cursors := file(map[string]any{"type": "task", "subject": "passed, for cursor", "ac": []string{"ok"}, "for_agent": "cursor", "model": "sonnet"}).Card.Key
	pass("cursor", cursors)
	goal := file(map[string]any{"type": "story", "subject": "verifying", "ac": []string{"ok"}, "children": []any{map[string]any{"type": "task", "subject": "t", "ac": []string{"ok"}}}})
	if _, err := st.MergeReport(ctx, apptest.RepoA, []string{goal.Children[0].Card.Key}, nil, core.System); err != nil {
		t.Fatal(err)
	}
	empty := file(map[string]any{"type": "story", "subject": "empty", "ac": []string{"ok"}}).Card.Key

	for _, tt := range []struct {
		agent, model string
		want         []string
	}{
		{"codex", "gpt-5", []string{anyone, goal.Card.Key, empty}},
		{"claude", "sonnet", []string{anyone}},
		{"cursor", "sonnet", []string{anyone, cursors}},
		{"cursor", "gpt-5", []string{anyone}},
	} {
		var got []string
		for _, c := range uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1,
			"agent": tt.agent, "model": tt.model, "goals": true, "plan": true}).Cards {
			got = append(got, c.Key)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("card_wait for %s on %s = %v, want %v", tt.agent, tt.model, got, tt.want)
		}
	}
}
