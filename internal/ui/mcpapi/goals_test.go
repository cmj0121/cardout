package mcpapi_test

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// proposalBlock is the fenced json block of task proposals a failed goal verification leaves.
var proposalBlock = regexp.MustCompile("(?s)```json\n(.*?)\n```")

// TestMCPGoalVerification walks a story through its goal verification over MCP: card_wait with
// goals offers it once its tasks merged, a failed check blocks it with task proposals that
// card_file_tree files as they are, and once those merge a passed check merges the story.
func TestMCPGoalVerification(t *testing.T) {
	mcpapi.FastWait(t)
	st := apptest.OpenStore(t)
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st).URL)
	ctx := context.Background()
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	tree := uitest.Call[core.Node](t, sess, "card_file_tree", map[string]any{"agent": "bot", "repo": apptest.RepoA, "root": map[string]any{
		"type": "story", "subject": "s", "ac": []string{"the feature works", "it is documented"},
		"children": []map[string]any{
			{"type": "task", "subject": "build", "ac": []string{"built"}},
			{"type": "task", "subject": "test", "ac": []string{"tested"}},
		},
	}})
	story := tree.Card.Key
	tasks := []string{tree.Children[0].Card.Key, tree.Children[1].Card.Key}
	human := core.Actor{Kind: "human", Name: "local"}
	if _, err := st.QueueCard(ctx, story, "", human); err != nil {
		t.Fatal(err)
	}
	merge := func(keys ...string) {
		t.Helper()
		if _, err := st.MergeReport(ctx, apptest.RepoA, keys, nil, core.System); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(goals bool) []string {
		t.Helper()
		m := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1}
		if goals {
			m["goals"] = true
		}
		var keys []string
		for _, c := range uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", m).Cards {
			keys = append(keys, c.Key)
		}
		return keys
	}
	pick := func() string {
		t.Helper()
		out := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", map[string]any{"agent": "claude-1", "key": story})
		if out.Status != "verifying" || out.PickToken == "" {
			t.Fatalf("pick of the story = %s, token %v", out.Status, out.PickToken != "")
		}
		return out.PickToken
	}

	uitest.CallFail(t, sess, "card_pick", map[string]any{"agent": "claude-1", "key": story}, "forbidden")
	merge(tasks...)
	if got := wait(false); len(got) != 0 {
		t.Fatalf("card_wait without goals = %v", got)
	}
	if got := wait(true); !slices.Equal(got, []string{story}) {
		t.Fatalf("card_wait with goals = %v, want %s", got, story)
	}

	token := pick()
	holder := map[string]any{"agent": "claude-1", "key": story, "pick_token": token, "text": "gap"}
	uitest.CallFail(t, sess, "card_fail", holder, "invalid")
	gaps := "## 未達成的 AC\n\n- `it is documented`：沒有文件。\n\n## 建議補的 task\n\n```json\n" +
		`[{"type":"task","subject":"Document the feature","summary":"The story's second AC needs docs.","ac":["docs/feature.md describes it"],"depends_on":["` + tasks[0] + `"]}]` +
		"\n```"
	holder["text"] = gaps
	blocked := uitest.Call[core.Card](t, sess, "card_block", holder)
	if blocked.Status != "blocked" || len(uitest.Call[core.Node](t, sess, "card_tree", map[string]any{"key": story}).Children) != 2 {
		t.Fatalf("blocked story = %s; nothing may be filed for it", blocked.Status)
	}
	if got := wait(true); len(got) != 0 {
		t.Fatalf("card_wait with a blocked story = %v", got)
	}

	// A human files the proposals exactly as the comment gives them.
	m := proposalBlock.FindStringSubmatch(blocked.Activity[len(blocked.Activity)-1].Text)
	if m == nil {
		t.Fatal("the block comment has no json proposals")
	}
	var proposals []mcpapi.TreeIn
	if err := json.Unmarshal([]byte(m[1]), &proposals); err != nil || len(proposals) == 0 {
		t.Fatalf("proposals %q: %v", m[1], err)
	}
	var filed []string
	for _, p := range proposals {
		raw, _ := json.Marshal(p)
		var root map[string]any
		if err := json.Unmarshal(raw, &root); err != nil {
			t.Fatal(err)
		}
		n := uitest.Call[core.Node](t, sess, "card_file_tree", map[string]any{"agent": "bot", "repo": apptest.RepoA, "parent": story, "root": root})
		if n.Card.Subject != p.Subject || !slices.Equal(n.Card.AC, p.AC) || !slices.Equal(n.Card.DependsOn, p.DependsOn) {
			t.Fatalf("filed proposal = %+v, want %+v", n.Card, p)
		}
		filed = append(filed, n.Card.Key)
	}
	if c := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": story}); c.Status != "queued" {
		t.Fatalf("story after its gaps were filed = %s, want queued", c.Status)
	}

	merge(filed...)
	if got := wait(true); !slices.Equal(got, []string{story}) {
		t.Fatalf("card_wait after the new task merged = %v", got)
	}
	token = pick()
	passed := uitest.Call[core.Card](t, sess, "card_pass", map[string]any{"agent": "claude-1", "key": story, "pick_token": token, "text": "- the feature works: yes\n- it is documented: yes"})
	if passed.Status != "merged" || passed.Pick != nil {
		t.Fatalf("passed story = %s, pick %+v", passed.Status, passed.Pick)
	}
}

// TestMCPCardWaitPlan checks card_wait with plan: it lists an unpicked empty epic or story in queued
// or planning only when asked, under the same queued_by rule as a task, never a goal with cards
// beneath it, and leaves the goals listing of a verifying story unchanged.
func TestMCPCardWaitPlan(t *testing.T) {
	mcpapi.FastWait(t)
	st := apptest.OpenStore(t)
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st).URL)
	ctx := context.Background()
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	file := func(typ string) string {
		t.Helper()
		return uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": typ, "subject": typ, "ac": []string{"ok"}}).Key
	}
	humanEpic, botStory, pickedEpic := file("epic"), file("story"), file("epic")
	tree := uitest.Call[core.Node](t, sess, "card_file_tree", map[string]any{"agent": "bot", "repo": apptest.RepoA, "root": map[string]any{
		"type": "story", "subject": "full", "ac": []string{"ok"},
		"children": []map[string]any{{"type": "task", "subject": "build", "ac": []string{"built"}}},
	}})
	fullStory, task := tree.Card.Key, tree.Children[0].Card.Key
	human, bot := core.Actor{Kind: "human", Name: "local"}, core.Actor{Kind: "agent", Name: "bot"}
	for _, q := range []struct {
		key string
		by  core.Actor
	}{{humanEpic, human}, {botStory, bot}, {pickedEpic, human}, {fullStory, human}} {
		if _, err := st.QueueCard(ctx, q.key, "", q.by); err != nil {
			t.Fatal(err)
		}
	}
	if out := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", map[string]any{"agent": "claude-1", "key": pickedEpic}); out.PickToken == "" {
		t.Fatalf("pick of the empty epic = %s, no token", out.Status)
	}
	wait := func(args map[string]any) []string {
		t.Helper()
		args["repo"], args["timeout_seconds"] = apptest.RepoA, 1
		var keys []string
		for _, c := range uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", args).Cards {
			keys = append(keys, c.Key)
		}
		return keys
	}
	for _, args := range []map[string]any{{}, {"goals": true}, {"queued_by": "any"}} {
		if got := wait(args); !slices.Equal(got, []string{task}) {
			t.Fatalf("card_wait %v = %v, want only %s", args, got, task)
		}
	}
	if got := wait(map[string]any{"plan": true}); !slices.Equal(got, []string{humanEpic, task}) {
		t.Fatalf("card_wait plan = %v, want %s,%s", got, humanEpic, task)
	}
	if got := wait(map[string]any{"plan": true, "goals": true, "queued_by": "any"}); !slices.Equal(got, []string{humanEpic, botStory, task}) {
		t.Fatalf("card_wait plan queued_by any = %v, want %s,%s,%s", got, humanEpic, botStory, task)
	}

	if _, err := st.MergeReport(ctx, apptest.RepoA, []string{task}, nil, core.System); err != nil {
		t.Fatal(err)
	}
	if got := wait(map[string]any{"goals": true}); !slices.Equal(got, []string{fullStory}) {
		t.Fatalf("card_wait goals = %v, want %s", got, fullStory)
	}
	if got := wait(map[string]any{"goals": true, "plan": true}); !slices.Equal(got, []string{humanEpic, fullStory}) {
		t.Fatalf("card_wait goals plan = %v, want %s,%s", got, humanEpic, fullStory)
	}
}
