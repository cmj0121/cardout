package mcpapi_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

var d8Tools = []string{
	"card_block", "card_close", "card_comment", "card_convert", "card_edit", "card_fail", "card_file", "card_file_tree",
	"card_get", "card_link", "card_list", "card_pass", "card_pick", "card_queue", "card_release", "card_renew",
	"card_status", "card_tree", "card_unqueue", "card_wait", "merge_due", "merge_report", "repo_register", "repo_rules",
	"repo_sync", "run_report", "skill_install", "skill_version",
}

// wire returns res's structured content as the JSON the server sent, decoded with encoding/json: a JSON number is
// a float64 and a JSON string a string, whatever Go type the client SDK decodes them into (go-sdk 1.9.0 and later
// hand numbers over as json.Number).
func wire(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return out
}

func TestMCPListTools(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" || strings.Contains(tool.Description, "\n") {
			t.Errorf("%s: description %q is not one line", tool.Name, tool.Description)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, d8Tools) {
		t.Fatalf("tools = %v, want %v", names, d8Tools)
	}
}

func TestMCPRemovedMergeToolsSayWhere(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	for _, name := range []string{"merge_due", "merge_report"} {
		res := uitest.CallTool(t, sess, name, map[string]any{"agent": "claude", "repo": apptest.RepoA, "landed": []string{"x"}})
		if !res.IsError || uitest.ResultText(res) != "invalid: the merge check now runs on the server; add this repository's URL on the board (Repo setup)" {
			t.Fatalf("%s: isError = %v, text = %q", name, res.IsError, uitest.ResultText(res))
		}
	}
}

func TestMCPToolsEndToEnd(t *testing.T) {
	rd := apptest.NewReader()
	rd.SetErr("https://example.invalid/cmj/cardout", &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork})
	sess := uitest.MCPSession(t, uitest.MCPServerWith(t, rd).URL)
	const agent = "claude"
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}

	repo := uitest.Call[core.Repo](t, sess, "repo_register", a("name", "cardout", "url", "https://example.invalid/cmj/cardout"))
	if repo.Hash != apptest.RepoA || repo.Name != "cardout" {
		t.Fatalf("repo = %+v", repo)
	}
	uitest.CallFail(t, sess, "repo_register", a("name", "again", "url", "https://example.invalid/cmj/cardout.git"), "conflict")

	synced := uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", a("repo", apptest.RepoA, "rules_yaml",
		"version: 1\nrepo:\n  hash: "+apptest.RepoA+"\nverify:\n  - make test\nblocked:\n  max_retries: 3\nagents:\n  language: zh-TW\n  auto_queued_by: any\n  merge_method: rebase\n  skills: [wisdom:code, wisdom:review]\n"))
	if synced.Repo.Hash != apptest.RepoA || synced.Source != "agent" || !slices.Equal(synced.Rules.Verify, []string{"make test"}) {
		t.Fatalf("repo_sync = %+v", synced)
	}
	if synced.Rules.Parallel != 3 {
		t.Errorf("repo_sync parallel = %d, want 3", synced.Rules.Parallel)
	}
	if synced.Rules.Language != "zh-TW" {
		t.Errorf("repo_sync language = %q, want zh-TW", synced.Rules.Language)
	}
	if synced.Rules.AutoQueuedBy != "any" {
		t.Errorf("repo_sync autoQueuedBy = %q, want any", synced.Rules.AutoQueuedBy)
	}
	if synced.Rules.MergeMethod != "rebase" {
		t.Errorf("repo_sync mergeMethod = %q, want rebase", synced.Rules.MergeMethod)
	}
	if !slices.Equal(synced.Rules.Skills, []string{"wisdom:code", "wisdom:review"}) {
		t.Errorf("repo_sync skills = %v", synced.Rules.Skills)
	}
	rules := uitest.Call[mcpapi.RepoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA})
	if rules.Parallel != 3 {
		t.Errorf("repo_rules parallel = %d, want 3", rules.Parallel)
	}
	if rules.Language != "zh-TW" {
		t.Errorf("repo_rules language = %q, want zh-TW", rules.Language)
	}
	if rules.AutoQueuedBy != "any" {
		t.Errorf("repo_rules autoQueuedBy = %q, want any", rules.AutoQueuedBy)
	}
	if rules.MergeMethod != "rebase" {
		t.Errorf("repo_rules mergeMethod = %q, want rebase", rules.MergeMethod)
	}
	if !slices.Equal(rules.Skills, []string{"wisdom:code", "wisdom:review"}) {
		t.Errorf("repo_rules skills = %v", rules.Skills)
	}
	if rules.MaxRetries != 3 || rules.MaxReviewRounds != 3 || rules.Repo.Hash != apptest.RepoA || rules.Repo.URL == nil || rules.Repo.ReadStatus != "unreadable" {
		t.Fatalf("repo_rules = %+v", rules)
	}

	task := uitest.Call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "task", "subject", "first", "ac", []string{"works"}))
	if task.Key != apptest.KeyA(1) || task.Status != "initial" {
		t.Fatalf("card_file = %+v", task)
	}
	tree := uitest.Call[core.Node](t, sess, "card_file_tree", a("repo", apptest.RepoA, "root", map[string]any{
		"type": "story", "subject": "story",
		"children": []any{map[string]any{"type": "task", "subject": "child", "ac": []string{"done"}}},
	}))
	if tree.Card.Key != apptest.KeyA(2) || len(tree.Children) != 1 || tree.Children[0].Card.Key != apptest.KeyA(3) {
		t.Fatalf("card_file_tree = %+v", tree)
	}

	list := uitest.Call[struct {
		Cards []map[string]any `json:"cards"`
	}](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "parent": apptest.KeyA(2)})
	if len(list.Cards) != 1 || list.Cards[0]["key"] != apptest.KeyA(3) {
		t.Fatalf("card_list parent = %+v", list.Cards)
	}
	if _, ok := list.Cards[0]["activity"]; ok {
		t.Error("card_list includes activity")
	}
	all := uitest.Call[mcpapi.CardListOut](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "type": []string{"task"}})
	if len(all.Cards) != 2 {
		t.Fatalf("card_list type = %d cards", len(all.Cards))
	}
	found := uitest.Call[mcpapi.CardListOut](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": "CHIL"})
	if len(found.Cards) != 1 || found.Cards[0].Key != apptest.KeyA(3) {
		t.Fatalf("card_list q = %+v", found.Cards)
	}
	uitest.CallFail(t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": strings.Repeat("x", 201)}, "invalid")
	if got := uitest.Call[core.Node](t, sess, "card_tree", map[string]any{"key": apptest.KeyA(2)}); len(got.Children) != 1 {
		t.Fatalf("card_tree = %+v", got)
	}

	key := apptest.KeyA(1)
	k := func(kv ...any) map[string]any { return a(append([]any{"key", key}, kv...)...) }
	var tok string
	h := func(kv ...any) map[string]any { return k(append([]any{"pick_token", tok}, kv...)...) }
	uitest.CallFail(t, sess, "card_pick", k(), "forbidden")
	if q := uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", k("text", "ready")); len(q.Cards) != 1 || q.Cards[0].Key != key || q.Cards[0].Status != "queued" ||
		q.Cards[0].Activity != nil || q.Cards[0].LastQueue == nil || q.Cards[0].LastQueue.At != q.Cards[0].UpdatedAt {
		t.Fatalf("card_queue = %+v", q)
	}
	if c := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": key}); c.Activity[len(c.Activity)-1].Text != "ready" {
		t.Fatalf("queue event = %+v", c.Activity[len(c.Activity)-1])
	}
	uitest.CallFail(t, sess, "card_queue", k(), "forbidden")
	if q := uitest.Call[mcpapi.CardsOut](t, sess, "card_unqueue", k()); len(q.Cards) != 1 || q.Cards[0].Status != "initial" {
		t.Fatalf("card_unqueue = %+v", q)
	}
	uitest.CallFail(t, sess, "card_unqueue", k(), "forbidden")
	uitest.CallFail(t, sess, "card_queue", map[string]any{"agent": " ", "key": key}, "invalid")
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", k())
	if q := uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", a("key", apptest.KeyA(2))); len(q.Cards) != 1 || q.Cards[0].Key != apptest.KeyA(3) {
		t.Fatalf("card_queue epic = %+v", q)
	}
	uitest.CallFail(t, sess, "card_queue", a("key", apptest.KeyA(2)), "invalid")
	uitest.CallFail(t, sess, "card_pick", k("model", "opus 4"), "invalid")
	picked := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", k("model", "claude-opus-4-5"))
	if picked.Pick == nil || picked.Pick.Agent != agent || picked.PickToken == "" ||
		picked.Pick.Model == nil || *picked.Pick.Model != "claude-opus-4-5" ||
		picked.Activity[len(picked.Activity)-1].Text != "Picked (model claude-opus-4-5)" {
		t.Fatalf("card_pick = %+v", picked)
	}
	tok = picked.PickToken
	uitest.CallFail(t, sess, "card_pick", map[string]any{"agent": "other", "key": key}, "conflict")
	uitest.CallFail(t, sess, "card_status", map[string]any{"agent": "other", "key": key, "pick_token": tok, "to": "planning", "text": "x"}, "forbidden")
	uitest.Call[core.Card](t, sess, "card_renew", h())
	uitest.CallFail(t, sess, "card_link", map[string]any{"agent": "other", "key": key, "pick_token": tok, "branch": "feat/x"}, "forbidden")
	uitest.CallFail(t, sess, "card_link", h(), "invalid")
	uitest.CallFail(t, sess, "card_link", h("branch", "-x"), "invalid")
	uitest.CallFail(t, sess, "card_link", h("pr", "not a url"), "invalid")
	if c := uitest.Call[core.Card](t, sess, "card_link", h("branch", "feat/x")); c.Branch == nil || *c.Branch != "feat/x" || c.PR != nil {
		t.Fatalf("card_link branch = %+v", c)
	}
	pr := "https://github.com/cmj/cardout/pull/7"
	if c := uitest.Call[core.Card](t, sess, "card_link", h("pr", pr)); *c.Branch != "feat/x" || c.PR == nil || *c.PR != pr ||
		c.Activity[len(c.Activity)-1].Kind != "link" {
		t.Fatalf("card_link pr = %+v", c)
	}
	for _, to := range []string{"planning", "processing", "verifying"} {
		if c := uitest.Call[core.Card](t, sess, "card_status", h("to", to, "text", "to "+to)); c.Status != to {
			t.Fatalf("card_status %s = %s", to, c.Status)
		}
	}
	uitest.CallFail(t, sess, "card_status", h("to", "merged", "text", "no"), "invalid")
	uitest.Call[core.Card](t, sess, "card_comment", h("text", "note"))
	if c := uitest.Call[core.Card](t, sess, "card_fail", h("text", "red")); c.Status != "processing" || c.VerifyFailures != 1 {
		t.Fatalf("card_fail = %+v", c)
	}
	uitest.Call[core.Card](t, sess, "card_status", h("to", "verifying", "text", "again"))
	if c := uitest.Call[core.Card](t, sess, "card_pass", h("text", "green")); c.PassedAt == nil {
		t.Fatalf("card_pass = %+v", c)
	}
	uitest.CallFail(t, sess, "card_status", h("to", "verifying", "text", "x", "changes_requested", true), "invalid")
	if c := uitest.Call[core.Card](t, sess, "card_status", h("to", "processing", "text", "PR got Request changes", "changes_requested", true)); c.Status != "processing" ||
		c.ReviewRounds != 1 || c.VerifyFailures != 1 || c.PassedAt != nil || c.Pick == nil {
		t.Fatalf("card_status changes_requested = %+v", c)
	}
	uitest.CallFail(t, sess, "card_status", h("to", "processing", "text", "x", "changes_requested", true), "invalid")
	uitest.Call[core.Card](t, sess, "card_status", h("to", "verifying", "text", "fixed"))
	if c := uitest.Call[core.Card](t, sess, "card_pass", h("text", "green")); c.PassedAt == nil || c.ReviewRounds != 1 {
		t.Fatalf("card_pass = %+v", c)
	}
	got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": key})
	if got.Status != "verifying" || got.PassedAt == nil || len(got.Activity) == 0 {
		t.Fatalf("card_get = %+v", got)
	}

	key = apptest.KeyA(3)
	tok = uitest.Call[mcpapi.PickOut](t, sess, "card_pick", k()).PickToken
	if c := uitest.Call[core.Card](t, sess, "card_release", h()); c.Pick != nil {
		t.Fatalf("card_release = %+v", c)
	}
	tok = uitest.Call[mcpapi.PickOut](t, sess, "card_pick", k()).PickToken
	if c := uitest.Call[core.Card](t, sess, "card_block", h("text", "stuck")); c.Status != "blocked" {
		t.Fatalf("card_block = %+v", c)
	}

	key = uitest.Call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "bug", "subject", "bug", "ac", []string{"fixed"})).Key
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", k())
	tok = uitest.Call[mcpapi.PickOut](t, sess, "card_pick", k()).PickToken
	if c := uitest.Call[core.Card](t, sess, "card_close", h("text", "wontfix")); c.Status != "closed" {
		t.Fatalf("card_close = %+v", c)
	}
}

func TestMCPFileTreeRefs(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "A", "url": "https://example.invalid/t/a"})
	task := func(subject string, kv ...any) map[string]any {
		m := map[string]any{"type": "task", "subject": subject}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	root := func(children ...any) map[string]any {
		return map[string]any{"agent": "a", "repo": apptest.RepoA, "root": map[string]any{"type": "story", "subject": "s", "children": children}}
	}
	tree := uitest.Call[core.Node](t, sess, "card_file_tree", root(
		task("T1", "ref", "t1"), task("T1 upper", "ref", "T1"), task("T2", "depends_on", []string{"t1", "T1"}),
	))
	t1, upper, t2 := tree.Children[0].Card, tree.Children[1].Card, tree.Children[2].Card
	if !slices.Equal(t2.DependsOn, []string{t1.Key, upper.Key}) {
		t.Fatalf("T2 depends on %v, want [%s %s]", t2.DependsOn, t1.Key, upper.Key)
	}
	uitest.CallFail(t, sess, "card_file_tree", root(task("a", "ref", "t1"), task("b", "ref", "t1")), "invalid")
	uitest.CallFail(t, sess, "card_file_tree", root(task("a", "ref", "co-1")), "invalid")
	uitest.CallFail(t, sess, "card_file_tree", root(task("a", "depends_on", []string{"t1"}), task("b", "ref", "t1")), "invalid")
	uitest.CallFail(t, sess, "card_file_tree", root(task("a", "ref", "t1"), task("b", "depends_on", []string{"<T1>"})), "not_found")
	if tree := uitest.Call[core.Node](t, sess, "card_tree", map[string]any{"key": apptest.KeyA(1)}); len(tree.Children) != 3 {
		t.Fatalf("rejected calls filed cards: %d children", len(tree.Children))
	}
}

func TestMCPErrorCodes(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	uitest.CallFail(t, sess, "card_get", map[string]any{"key": apptest.KeyA(9)}, "not_found")
	uitest.CallFail(t, sess, "card_pick", map[string]any{"agent": "  ", "key": apptest.KeyA(1)}, "invalid")
	uitest.CallFail(t, sess, "card_pick", map[string]any{"agent": strings.Repeat("a", core.MaxAgentName+1), "key": apptest.KeyA(1)}, "invalid")
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "A", "url": "https://example.invalid/t/a"})
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "B", "url": "https://example.invalid/t/b"})
	uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "a", "repo": apptest.RepoB, "type": "story", "subject": "s"})
	uitest.CallFail(t, sess, "card_file", map[string]any{"agent": "a", "repo": apptest.RepoA, "type": "task", "subject": "t",
		"parent": "CO-" + apptest.RepoB + "-1"}, "cross_repo")
	uitest.CallFail(t, sess, "card_pick", map[string]any{"agent": "a", "key": "CO-" + apptest.RepoB + "-1"}, "forbidden")
	uitest.CallFail(t, sess, "card_file", map[string]any{"agent": "a", "repo": apptest.RepoB, "type": "story", "subject": "t",
		"parent": "CO-" + apptest.RepoB + "-1"}, "invalid")
	uitest.CallFail(t, sess, "card_file_tree", map[string]any{"agent": "a", "repo": apptest.RepoB, "root": map[string]any{
		"type": "epic", "subject": "e", "children": []any{map[string]any{"type": "task", "subject": "t"}},
	}}, "invalid")
}

// TestMCPOutputWireTypes checks that the tools' structured output keeps its JSON types on the wire: numbers stay
// JSON numbers and strings stay strings, whatever the client SDK decodes them into.
func TestMCPOutputWireTypes(t *testing.T) {
	st := apptest.OpenStore(t)
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st).URL)
	ctx := context.Background()
	human := core.Actor{Kind: "human", Name: "local"}
	out := func(name string, args map[string]any) map[string]any {
		t.Helper()
		res := uitest.CallTool(t, sess, name, args)
		if res.IsError {
			t.Fatalf("%s: %s", name, uitest.ResultText(res))
		}
		return wire(t, res)
	}
	field := func(m map[string]any, path ...string) any {
		t.Helper()
		var v any = m
		for _, p := range path {
			obj, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("%v: %#v is not an object", path, v)
			}
			v = obj[p]
		}
		return v
	}
	check := func(tool string, m map[string]any, numbers, strs, bools [][]string) {
		t.Helper()
		for _, p := range numbers {
			if v, ok := field(m, p...).(float64); !ok {
				t.Errorf("%s %v = %#v, want a JSON number", tool, p, field(m, p...))
			} else if v != float64(int64(v)) {
				t.Errorf("%s %v = %v, want an integer", tool, p, v)
			}
		}
		for _, p := range strs {
			if _, ok := field(m, p...).(string); !ok {
				t.Errorf("%s %v = %#v, want a JSON string", tool, p, field(m, p...))
			}
		}
		for _, p := range bools {
			if _, ok := field(m, p...).(bool); !ok {
				t.Errorf("%s %v = %#v, want a JSON boolean", tool, p, field(m, p...))
			}
		}
	}
	cardNumbers := [][]string{{"id"}, {"rank"}, {"round"}, {"reviewRounds"}, {"verifyFailures"}, {"mergeChecks"}}
	cardStrings := [][]string{{"key"}, {"shortKey"}, {"repo"}, {"type"}, {"status"}, {"subject"}, {"createdAt"}}

	reg := out("repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	check("repo_register", reg, nil, [][]string{{"hash"}, {"name"}, {"url"}}, nil)

	synced := out("repo_sync", map[string]any{"agent": "bot", "repo": apptest.RepoA, "rules_yaml": "version: 1\nrepo:\n  hash: " + apptest.RepoA + "\nblocked:\n  max_retries: 4\n"})
	check("repo_sync", synced,
		[][]string{{"rules", "maxRetries"}, {"rules", "maxReviewRounds"}, {"rules", "handleTimeMinutes"}, {"rules", "mergeIntervalMinutes"}, {"rules", "mergeLimit"}, {"rules", "parallel"}},
		[][]string{{"source"}, {"rulesFile"}, {"rules", "trailer"}, {"rules", "mergeMethod"}, {"repo", "hash"}},
		[][]string{{"rules", "onMissingAc"}, {"rules", "autoMerge"}})
	if got := field(synced, "rules", "maxRetries"); got != float64(4) {
		t.Errorf("repo_sync maxRetries = %#v, want 4", got)
	}

	filed := out("card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "wire", "ac": []string{"ok"}})
	check("card_file", filed, cardNumbers, cardStrings, [][]string{{"routine"}, {"derived"}})
	if _, err := st.QueueCard(ctx, apptest.KeyA(1), "", human); err != nil {
		t.Fatal(err)
	}

	picked := out("card_pick", map[string]any{"agent": "bot", "key": apptest.KeyA(1)})
	check("card_pick", picked, cardNumbers, append(cardStrings, []string{"pick_token"}, []string{"pick", "agent"}, []string{"pick", "leaseUntil"}), nil)

	got := out("card_get", map[string]any{"key": apptest.KeyA(1)})
	check("card_get", got, cardNumbers, cardStrings, nil)
	if id := field(got, "id"); id != float64(1) {
		t.Errorf("card_get id = %#v, want 1", id)
	}

	listed := out("card_list", map[string]any{"repo": apptest.RepoA})
	cards, ok := listed["cards"].([]any)
	if !ok || len(cards) != 1 {
		t.Fatalf("card_list cards = %#v, want one card", listed["cards"])
	}
	check("card_list", cards[0].(map[string]any), [][]string{{"id"}, {"rank"}}, [][]string{{"key"}, {"status"}, {"subject"}}, nil)
}
