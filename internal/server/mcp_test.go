package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
	"github.com/cmj0121/cardout/skill"
)

var d8Tools = []string{
	"card_block", "card_close", "card_comment", "card_convert", "card_fail", "card_file", "card_file_tree",
	"card_get", "card_link", "card_list", "card_pass", "card_pick", "card_queue", "card_release", "card_renew",
	"card_status", "card_tree", "card_unqueue", "card_wait", "merge_due", "merge_report", "repo_register", "repo_rules",
	"repo_sync", "run_report", "skill_install", "skill_version",
}

// mcpServer serves the full handler stack (guard and headers included) on a loopback httptest server.
func mcpServer(t *testing.T) *httptest.Server {
	t.Helper()
	return mcpServerWith(t, apptest.NewReader())
}

// mcpServerWith is mcpServer reading repositories through rd.
func mcpServerWith(t *testing.T, rd *apptest.Reader) *httptest.Server {
	t.Helper()
	return mcpServerOn(t, apptest.OpenStore(t), WithReader(rd))
}

// mcpServerOn is mcpServer over st with opts.
func mcpServerOn(t *testing.T, st store.Store, opts ...Option) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	guard, err := hostGuard(newTestServer(zerolog.Nop(), st, opts...), srv.Listener.Addr().String(), "", zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = securityHeaders(guard)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func mcpSession(t *testing.T, url string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	sess, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: url + "/mcp"}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

func callTool(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func call[T any](t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res := callTool(t, sess, name, args)
	if res.IsError {
		t.Fatalf("%s: tool error %s", name, resultText(res))
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%s: decode %s: %v", name, b, err)
	}
	return out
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

func resultText(res *mcp.CallToolResult) string {
	if len(res.Content) == 0 {
		return ""
	}
	if tc, ok := res.Content[0].(*mcp.TextContent); ok {
		return tc.Text
	}
	return ""
}

func callFail(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any, code string) {
	t.Helper()
	res := callTool(t, sess, name, args)
	if !res.IsError || !strings.HasPrefix(resultText(res), code+": ") {
		t.Fatalf("%s: isError = %v, text = %q, want %s: ...", name, res.IsError, resultText(res), code)
	}
}

func TestMCPListTools(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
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

func TestMCPSkillVersion(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	if got := call[skillVersionOut](t, sess, "skill_version", map[string]any{}); got.Version != skill.Default().Version() {
		t.Errorf("skill_version = %q, want %q", got.Version, skill.Default().Version())
	}
}

func TestMCPSkillInstall(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	got := call[skillInstallOut](t, sess, "skill_install", map[string]any{})
	if got.Version != skill.Default().Version() || got.Command != skill.Default().InstallCommand() || !slices.Equal(got.Files, skill.Default().InstallFiles()) {
		t.Fatalf("skill_install = {%q, %v, %d bytes}, want the embedded skill", got.Version, got.Files, len(got.Command))
	}
	if got.Files[len(got.Files)-1] != skill.VersionFile {
		t.Errorf("files = %v, want %s last", got.Files, skill.VersionFile)
	}
}

func TestMCPSkillToolsTakeAnAgent(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	for _, a := range skill.Agents() {
		if got := call[skillVersionOut](t, sess, "skill_version", map[string]any{"agent": a.Name}); got.Version != a.Version() {
			t.Errorf("skill_version %s = %q, want %q", a.Name, got.Version, a.Version())
		}
		got := call[skillInstallOut](t, sess, "skill_install", map[string]any{"agent": a.Name})
		if got.Version != a.Version() || got.Command != a.InstallCommand() || !slices.Equal(got.Files, a.InstallFiles()) {
			t.Errorf("skill_install %s = {%q, %v}, want its own skill", a.Name, got.Version, got.Files)
		}
	}
	// No agent is the default agent, exactly as before the parameter.
	def := call[skillInstallOut](t, sess, "skill_install", map[string]any{})
	named := call[skillInstallOut](t, sess, "skill_install", map[string]any{"agent": skill.DefaultAgent})
	if def.Version != named.Version || def.Command != named.Command || !slices.Equal(def.Files, named.Files) {
		t.Errorf("skill_install without agent differs from agent %s", skill.DefaultAgent)
	}
	for _, name := range []string{"skill_version", "skill_install"} {
		res := callTool(t, sess, name, map[string]any{"agent": "nope"})
		if !res.IsError || !strings.HasPrefix(resultText(res), "invalid: agent must be one of: "+strings.Join(skill.AgentNames(), ", ")) {
			t.Errorf("%s agent nope: isError = %v, text = %q", name, res.IsError, resultText(res))
		}
	}
}

// TestMCPSkillToolsServeGrok: skill_version and skill_install with agent grok answer Grok's own skill, whose command
// writes only its SKILL.md, the shared protocol and VERSION.
func TestMCPSkillToolsServeGrok(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	grok, ok := skill.Lookup("grok")
	if !ok {
		t.Fatal("no grok agent")
	}
	if got := call[skillVersionOut](t, sess, "skill_version", map[string]any{"agent": "grok"}); got.Version != grok.Version() ||
		got.Version == skill.Default().Version() {
		t.Errorf("skill_version grok = %q, want its own %q", got.Version, grok.Version())
	}
	got := call[skillInstallOut](t, sess, "skill_install", map[string]any{"agent": "grok"})
	if want := []string{"SKILL.md", skill.ProtocolFile, skill.VersionFile}; !slices.Equal(got.Files, want) {
		t.Errorf("skill_install grok files = %v, want %v", got.Files, want)
	}
	if !strings.Contains(got.Command, "cat > 'SKILL.md' <<'") || strings.Contains(got.Command, "AGENTS.md' <<'") {
		t.Errorf("skill_install grok command does not write SKILL.md alone:\n%s", got.Command)
	}
}

// TestMCPSkillToolsServeCodex: skill_version and skill_install with agent codex answer Codex's own instructions,
// whose command writes its AGENTS.md, the shared protocol and VERSION, then keeps the CardOut block.
func TestMCPSkillToolsServeCodex(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	codex, ok := skill.Lookup("codex")
	if !ok {
		t.Fatal("no codex agent")
	}
	if got := call[skillVersionOut](t, sess, "skill_version", map[string]any{"agent": "codex"}); got.Version != codex.Version() ||
		got.Version == skill.Default().Version() {
		t.Errorf("skill_version codex = %q, want its own %q", got.Version, codex.Version())
	}
	got := call[skillInstallOut](t, sess, "skill_install", map[string]any{"agent": "codex"})
	if want := []string{"AGENTS.md", skill.ProtocolFile, skill.VersionFile}; !slices.Equal(got.Files, want) {
		t.Errorf("skill_install codex files = %v, want %v", got.Files, want)
	}
	if got.Command != codex.InstallCommand() || !strings.Contains(got.Command, "cat > 'AGENTS.md' <<'") ||
		!strings.Contains(got.Command, `CARDOUT_AGENTS_MD:-../AGENTS.md`) {
		t.Errorf("skill_install codex command does not write AGENTS.md and the block:\n%s", got.Command)
	}
}

func TestMCPRemovedMergeToolsSayWhere(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	for _, name := range []string{"merge_due", "merge_report"} {
		res := callTool(t, sess, name, map[string]any{"agent": "claude", "repo": apptest.RepoA, "landed": []string{"x"}})
		if !res.IsError || resultText(res) != "invalid: the merge check now runs on the server; add this repository's URL on the board (Repo setup)" {
			t.Fatalf("%s: isError = %v, text = %q", name, res.IsError, resultText(res))
		}
	}
}

func TestMCPToolsEndToEnd(t *testing.T) {
	rd := apptest.NewReader()
	rd.SetErr("https://example.invalid/cmj/cardout", &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork})
	sess := mcpSession(t, mcpServerWith(t, rd).URL)
	const agent = "claude"
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}

	repo := call[core.Repo](t, sess, "repo_register", a("name", "cardout", "url", "https://example.invalid/cmj/cardout"))
	if repo.Hash != apptest.RepoA || repo.Name != "cardout" {
		t.Fatalf("repo = %+v", repo)
	}
	callFail(t, sess, "repo_register", a("name", "again", "url", "https://example.invalid/cmj/cardout.git"), "conflict")

	synced := call[repoSyncOut](t, sess, "repo_sync", a("repo", apptest.RepoA, "rules_yaml",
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
	rules := call[repoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA})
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

	task := call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "task", "subject", "first", "ac", []string{"works"}))
	if task.Key != apptest.KeyA(1) || task.Status != "initial" {
		t.Fatalf("card_file = %+v", task)
	}
	tree := call[core.Node](t, sess, "card_file_tree", a("repo", apptest.RepoA, "root", map[string]any{
		"type": "story", "subject": "story",
		"children": []any{map[string]any{"type": "task", "subject": "child", "ac": []string{"done"}}},
	}))
	if tree.Card.Key != apptest.KeyA(2) || len(tree.Children) != 1 || tree.Children[0].Card.Key != apptest.KeyA(3) {
		t.Fatalf("card_file_tree = %+v", tree)
	}

	list := call[struct {
		Cards []map[string]any `json:"cards"`
	}](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "parent": apptest.KeyA(2)})
	if len(list.Cards) != 1 || list.Cards[0]["key"] != apptest.KeyA(3) {
		t.Fatalf("card_list parent = %+v", list.Cards)
	}
	if _, ok := list.Cards[0]["activity"]; ok {
		t.Error("card_list includes activity")
	}
	all := call[cardListOut](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "type": []string{"task"}})
	if len(all.Cards) != 2 {
		t.Fatalf("card_list type = %d cards", len(all.Cards))
	}
	found := call[cardListOut](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": "CHIL"})
	if len(found.Cards) != 1 || found.Cards[0].Key != apptest.KeyA(3) {
		t.Fatalf("card_list q = %+v", found.Cards)
	}
	callFail(t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": strings.Repeat("x", 201)}, "invalid")
	if got := call[core.Node](t, sess, "card_tree", map[string]any{"key": apptest.KeyA(2)}); len(got.Children) != 1 {
		t.Fatalf("card_tree = %+v", got)
	}

	key := apptest.KeyA(1)
	k := func(kv ...any) map[string]any { return a(append([]any{"key", key}, kv...)...) }
	var tok string
	h := func(kv ...any) map[string]any { return k(append([]any{"pick_token", tok}, kv...)...) }
	callFail(t, sess, "card_pick", k(), "forbidden")
	if q := call[cardsOut](t, sess, "card_queue", k("text", "ready")); len(q.Cards) != 1 || q.Cards[0].Key != key || q.Cards[0].Status != "queued" ||
		q.Cards[0].Activity != nil || q.Cards[0].LastQueue == nil || q.Cards[0].LastQueue.At != q.Cards[0].UpdatedAt {
		t.Fatalf("card_queue = %+v", q)
	}
	if c := call[core.Card](t, sess, "card_get", map[string]any{"key": key}); c.Activity[len(c.Activity)-1].Text != "ready" {
		t.Fatalf("queue event = %+v", c.Activity[len(c.Activity)-1])
	}
	callFail(t, sess, "card_queue", k(), "forbidden")
	if q := call[cardsOut](t, sess, "card_unqueue", k()); len(q.Cards) != 1 || q.Cards[0].Status != "initial" {
		t.Fatalf("card_unqueue = %+v", q)
	}
	callFail(t, sess, "card_unqueue", k(), "forbidden")
	callFail(t, sess, "card_queue", map[string]any{"agent": " ", "key": key}, "invalid")
	call[cardsOut](t, sess, "card_queue", k())
	if q := call[cardsOut](t, sess, "card_queue", a("key", apptest.KeyA(2))); len(q.Cards) != 1 || q.Cards[0].Key != apptest.KeyA(3) {
		t.Fatalf("card_queue epic = %+v", q)
	}
	callFail(t, sess, "card_queue", a("key", apptest.KeyA(2)), "invalid")
	callFail(t, sess, "card_pick", k("model", "opus 4"), "invalid")
	picked := call[pickOut](t, sess, "card_pick", k("model", "claude-opus-4-5"))
	if picked.Pick == nil || picked.Pick.Agent != agent || picked.PickToken == "" ||
		picked.Pick.Model == nil || *picked.Pick.Model != "claude-opus-4-5" ||
		picked.Activity[len(picked.Activity)-1].Text != "Picked (model claude-opus-4-5)" {
		t.Fatalf("card_pick = %+v", picked)
	}
	tok = picked.PickToken
	callFail(t, sess, "card_pick", map[string]any{"agent": "other", "key": key}, "conflict")
	callFail(t, sess, "card_status", map[string]any{"agent": "other", "key": key, "pick_token": tok, "to": "planning", "text": "x"}, "forbidden")
	call[core.Card](t, sess, "card_renew", h())
	callFail(t, sess, "card_link", map[string]any{"agent": "other", "key": key, "pick_token": tok, "branch": "feat/x"}, "forbidden")
	callFail(t, sess, "card_link", h(), "invalid")
	callFail(t, sess, "card_link", h("branch", "-x"), "invalid")
	callFail(t, sess, "card_link", h("pr", "not a url"), "invalid")
	if c := call[core.Card](t, sess, "card_link", h("branch", "feat/x")); c.Branch == nil || *c.Branch != "feat/x" || c.PR != nil {
		t.Fatalf("card_link branch = %+v", c)
	}
	pr := "https://github.com/cmj/cardout/pull/7"
	if c := call[core.Card](t, sess, "card_link", h("pr", pr)); *c.Branch != "feat/x" || c.PR == nil || *c.PR != pr ||
		c.Activity[len(c.Activity)-1].Kind != "link" {
		t.Fatalf("card_link pr = %+v", c)
	}
	for _, to := range []string{"planning", "processing", "verifying"} {
		if c := call[core.Card](t, sess, "card_status", h("to", to, "text", "to "+to)); c.Status != to {
			t.Fatalf("card_status %s = %s", to, c.Status)
		}
	}
	callFail(t, sess, "card_status", h("to", "merged", "text", "no"), "invalid")
	call[core.Card](t, sess, "card_comment", h("text", "note"))
	if c := call[core.Card](t, sess, "card_fail", h("text", "red")); c.Status != "processing" || c.VerifyFailures != 1 {
		t.Fatalf("card_fail = %+v", c)
	}
	call[core.Card](t, sess, "card_status", h("to", "verifying", "text", "again"))
	if c := call[core.Card](t, sess, "card_pass", h("text", "green")); c.PassedAt == nil {
		t.Fatalf("card_pass = %+v", c)
	}
	callFail(t, sess, "card_status", h("to", "verifying", "text", "x", "changes_requested", true), "invalid")
	if c := call[core.Card](t, sess, "card_status", h("to", "processing", "text", "PR got Request changes", "changes_requested", true)); c.Status != "processing" ||
		c.ReviewRounds != 1 || c.VerifyFailures != 1 || c.PassedAt != nil || c.Pick == nil {
		t.Fatalf("card_status changes_requested = %+v", c)
	}
	callFail(t, sess, "card_status", h("to", "processing", "text", "x", "changes_requested", true), "invalid")
	call[core.Card](t, sess, "card_status", h("to", "verifying", "text", "fixed"))
	if c := call[core.Card](t, sess, "card_pass", h("text", "green")); c.PassedAt == nil || c.ReviewRounds != 1 {
		t.Fatalf("card_pass = %+v", c)
	}
	got := call[core.Card](t, sess, "card_get", map[string]any{"key": key})
	if got.Status != "verifying" || got.PassedAt == nil || len(got.Activity) == 0 {
		t.Fatalf("card_get = %+v", got)
	}

	key = apptest.KeyA(3)
	tok = call[pickOut](t, sess, "card_pick", k()).PickToken
	if c := call[core.Card](t, sess, "card_release", h()); c.Pick != nil {
		t.Fatalf("card_release = %+v", c)
	}
	tok = call[pickOut](t, sess, "card_pick", k()).PickToken
	if c := call[core.Card](t, sess, "card_block", h("text", "stuck")); c.Status != "blocked" {
		t.Fatalf("card_block = %+v", c)
	}

	key = call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "bug", "subject", "bug", "ac", []string{"fixed"})).Key
	call[cardsOut](t, sess, "card_queue", k())
	tok = call[pickOut](t, sess, "card_pick", k()).PickToken
	if c := call[core.Card](t, sess, "card_close", h("text", "wontfix")); c.Status != "closed" {
		t.Fatalf("card_close = %+v", c)
	}
}

func TestMCPFileTreeRefs(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "A", "url": "https://example.invalid/t/a"})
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
	tree := call[core.Node](t, sess, "card_file_tree", root(
		task("T1", "ref", "t1"), task("T1 upper", "ref", "T1"), task("T2", "depends_on", []string{"t1", "T1"}),
	))
	t1, upper, t2 := tree.Children[0].Card, tree.Children[1].Card, tree.Children[2].Card
	if !slices.Equal(t2.DependsOn, []string{t1.Key, upper.Key}) {
		t.Fatalf("T2 depends on %v, want [%s %s]", t2.DependsOn, t1.Key, upper.Key)
	}
	callFail(t, sess, "card_file_tree", root(task("a", "ref", "t1"), task("b", "ref", "t1")), "invalid")
	callFail(t, sess, "card_file_tree", root(task("a", "ref", "co-1")), "invalid")
	callFail(t, sess, "card_file_tree", root(task("a", "depends_on", []string{"t1"}), task("b", "ref", "t1")), "invalid")
	callFail(t, sess, "card_file_tree", root(task("a", "ref", "t1"), task("b", "depends_on", []string{"<T1>"})), "not_found")
	if tree := call[core.Node](t, sess, "card_tree", map[string]any{"key": apptest.KeyA(1)}); len(tree.Children) != 3 {
		t.Fatalf("rejected calls filed cards: %d children", len(tree.Children))
	}
}

func TestMCPErrorCodes(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	callFail(t, sess, "card_get", map[string]any{"key": apptest.KeyA(9)}, "not_found")
	callFail(t, sess, "card_pick", map[string]any{"agent": "  ", "key": apptest.KeyA(1)}, "invalid")
	callFail(t, sess, "card_pick", map[string]any{"agent": strings.Repeat("a", core.MaxAgentName+1), "key": apptest.KeyA(1)}, "invalid")
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "A", "url": "https://example.invalid/t/a"})
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "B", "url": "https://example.invalid/t/b"})
	call[core.Card](t, sess, "card_file", map[string]any{"agent": "a", "repo": apptest.RepoB, "type": "story", "subject": "s"})
	callFail(t, sess, "card_file", map[string]any{"agent": "a", "repo": apptest.RepoA, "type": "task", "subject": "t",
		"parent": "CO-" + apptest.RepoB + "-1"}, "cross_repo")
	callFail(t, sess, "card_pick", map[string]any{"agent": "a", "key": "CO-" + apptest.RepoB + "-1"}, "forbidden")
	callFail(t, sess, "card_file", map[string]any{"agent": "a", "repo": apptest.RepoB, "type": "story", "subject": "t",
		"parent": "CO-" + apptest.RepoB + "-1"}, "invalid")
	callFail(t, sess, "card_file_tree", map[string]any{"agent": "a", "repo": apptest.RepoB, "root": map[string]any{
		"type": "epic", "subject": "e", "children": []any{map[string]any{"type": "task", "subject": "t"}},
	}}, "invalid")
}

func TestMCPRepoRegisterReadsRemote(t *testing.T) {
	rd := apptest.NewReader()
	const url = "https://github.com/cmj/cardout"
	rd.SetFile(url, "version: 1\nrepo:\n  hash: 1234ABCD\nverify:\n  - go test ./...\n")
	sess := mcpSession(t, mcpServerWith(t, rd).URL)

	repo := call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": "git@github.com:CMJ/cardout.git"})
	if repo.Hash != apptest.RepoA || repo.Name != "cmj/cardout" || repo.URL == nil || *repo.URL != url || repo.ReadStatus != "ok" ||
		repo.RulesHash == nil || *repo.RulesHash != "1234ABCD" || repo.LastReadAt == nil {
		t.Fatalf("repo_register = %+v", repo)
	}
	rd.SetErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	probes := len(rd.Probed())
	res := callTool(t, sess, "repo_register", map[string]any{"agent": "a", "url": url + ".git"})
	if !res.IsError || resultText(res) != "conflict: repository "+url+" already exists as "+apptest.RepoA {
		t.Fatalf("duplicate = %v %q", res.IsError, resultText(res))
	}
	if n := len(rd.Probed()); n != probes {
		t.Errorf("duplicate probed %d times", n-probes)
	}
	rd.SetErr(url, nil)
	if res := callTool(t, sess, "repo_register", map[string]any{"agent": "a", "hash": apptest.RepoB, "url": "https://github.com/x/y"}); !res.IsError {
		t.Fatal("repo_register accepted a hash")
	}

	rd.SetFile(url, "version: 1\nverify:\n  - make test\n")
	synced := call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "rules_yaml": "version: 1\nverify:\n  - ignored\n"})
	if synced.Source != "remote" || synced.RulesFile != "present" || !slices.Equal(synced.Rules.Verify, []string{"make test"}) ||
		synced.Repo.RulesHash != nil {
		t.Fatalf("repo_sync remote = %+v", synced)
	}
	if synced.Repo.LastCheckAt == nil || synced.Repo.NextCheckAt == nil || *synced.Repo.NextCheckAt <= *synced.Repo.LastCheckAt {
		t.Fatalf("repo_sync check times = %v, %v", synced.Repo.LastCheckAt, synced.Repo.NextCheckAt)
	}
	if got := call[repoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA}); got.Repo.NextCheckAt == nil ||
		*got.Repo.NextCheckAt != *synced.Repo.NextCheckAt {
		t.Fatalf("repo_rules check times = %v, want %v", got.Repo.NextCheckAt, *synced.Repo.NextCheckAt)
	}

	rd.SetErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	callFail(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA}, "invalid")
	synced = call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "rules_yaml": "version: 1\nverify:\n  - from agent\n"})
	if synced.Source != "agent" || synced.RulesFile != "unknown" || !slices.Equal(synced.Rules.Verify, []string{"from agent"}) ||
		synced.Repo.ReadStatus != "unreadable" || synced.Repo.LastReadError == nil || !strings.Contains(*synced.Repo.LastReadError, "auth") {
		t.Fatalf("repo_sync agent = %+v", synced)
	}
	callFail(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoC, "rules_yaml": "version: 1\n"}, "not_found")

	// repo_rules reads what the board stored: it neither reads the repository nor shows the token.
	rd.SetErr(url, nil)
	rd.SetFile(url, "version: 1\nrepo:\n  hash: 1234ABCD\n")
	res = callTool(t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA})
	if res.IsError || strings.Contains(resultText(res), `"token"`) {
		t.Fatalf("repo_rules = %v %q", res.IsError, resultText(res))
	}
	got := call[repoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA})
	if !slices.Equal(got.Verify, []string{"from agent"}) || got.Repo.URL == nil || *got.Repo.URL != url ||
		got.Repo.ReadStatus != "unreadable" || got.Repo.RulesHash != nil || *got.Repo.LastReadAt != *synced.Repo.LastReadAt {
		t.Fatalf("repo_rules = %+v", got)
	}
	callFail(t, sess, "repo_rules", map[string]any{"repo": apptest.RepoC}, "not_found")
}

// fastWait makes card_wait poll every millisecond for the test.
func fastWait(t *testing.T) {
	t.Helper()
	old := waitPoll
	waitPoll = time.Millisecond
	t.Cleanup(func() { waitPoll = old })
}

func TestMCPCardWait(t *testing.T) {
	fastWait(t)
	sess := mcpSession(t, mcpServer(t).URL)
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "bot"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	for _, typ := range []string{"task", "bug", "story", "task"} {
		call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", typ, "subject", typ, "ac", []string{"ok"}))
	}
	wait := func(kv ...any) []string {
		t.Helper()
		m := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "queued_by": "any"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		out := call[cardListOut](t, sess, "card_wait", m)
		var keys []string
		for _, c := range out.Cards {
			if c.Activity != nil {
				t.Errorf("card_wait %s includes activity", c.Key)
			}
			keys = append(keys, c.Key)
		}
		return keys
	}

	start := time.Now()
	if got := wait(); got != nil {
		t.Fatalf("card_wait with only initial cards = %v", got)
	}
	if d := time.Since(start); d < time.Second {
		t.Errorf("card_wait timed out after %v, want 1s", d)
	}

	call[cardsOut](t, sess, "card_queue", with("key", apptest.KeyA(1)))
	call[cardsOut](t, sess, "card_queue", with("key", apptest.KeyA(2)))
	call[cardsOut](t, sess, "card_queue", with("key", apptest.KeyA(4)))
	tok := call[pickOut](t, sess, "card_pick", with("key", apptest.KeyA(4))).PickToken
	start = time.Now()
	if got := wait(); !slices.Equal(got, []string{apptest.KeyA(1), apptest.KeyA(2)}) {
		t.Fatalf("card_wait = %v, want %s,%s (unpicked tasks and bugs only)", got, apptest.KeyA(1), apptest.KeyA(2))
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("card_wait took %v with cards ready", d)
	}
	if got := wait("exclude", []string{apptest.KeyA(1)}); !slices.Equal(got, []string{apptest.KeyA(2)}) {
		t.Fatalf("card_wait exclude = %v", got)
	}
	if got := wait("exclude", []string{apptest.KeyA(1), apptest.KeyA(2)}); got != nil {
		t.Fatalf("card_wait all excluded = %v", got)
	}

	released := make(chan error, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "card_release", Arguments: with("key", apptest.KeyA(4), "pick_token", tok)})
		if err == nil && res.IsError {
			err = errors.New(resultText(res))
		}
		released <- err
	}()
	if got := wait("exclude", []string{apptest.KeyA(1), apptest.KeyA(2)}, "timeout_seconds", 5); !slices.Equal(got, []string{apptest.KeyA(4)}) {
		t.Fatalf("card_wait mid-wait = %v, want %s", got, apptest.KeyA(4))
	}
	if err := <-released; err != nil {
		t.Fatalf("card_release: %v", err)
	}

	for _, s := range []int{-1, 121} {
		callFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": s}, "invalid")
	}
	callFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "exclude": make([]string, 501)}, "invalid")
	callFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "queued_by": "agent"}, "invalid")
	callFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoB}, "not_found")
}

func TestMCPCardWaitQueuedBy(t *testing.T) {
	fastWait(t)
	st := apptest.OpenStore(t)
	sess := mcpSession(t, mcpServerOn(t, st).URL)
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	for range 4 {
		call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "t", "ac": []string{"ok"}})
	}
	ctx := context.Background()
	human, bot := core.Actor{Kind: "human", Name: "local"}, core.Actor{Kind: "agent", Name: "bot"}
	steps := []struct {
		key string
		fn  func(context.Context, string, string, core.Actor) ([]core.Card, error)
		by  core.Actor
	}{
		{apptest.KeyA(1), st.QueueCard, human},
		{apptest.KeyA(2), st.QueueCard, bot},
		{apptest.KeyA(3), st.QueueCard, human}, {apptest.KeyA(3), st.UnqueueCard, human}, {apptest.KeyA(3), st.QueueCard, bot},
		{apptest.KeyA(4), st.QueueCard, bot}, {apptest.KeyA(4), st.UnqueueCard, bot}, {apptest.KeyA(4), st.QueueCard, human},
	}
	for _, s := range steps {
		if _, err := s.fn(ctx, s.key, "", s.by); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(queuedBy string) []string {
		t.Helper()
		m := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1}
		if queuedBy != "" {
			m["queued_by"] = queuedBy
		}
		var keys []string
		for _, c := range call[cardListOut](t, sess, "card_wait", m).Cards {
			keys = append(keys, c.Key)
		}
		return keys
	}
	for _, by := range []string{"", "human"} {
		if got := wait(by); !slices.Equal(got, []string{apptest.KeyA(1), apptest.KeyA(4)}) {
			t.Fatalf("card_wait queued_by %q = %v, want %s,%s (last queued by a person)", by, got, apptest.KeyA(1), apptest.KeyA(4))
		}
	}
	if got := wait("any"); !slices.Equal(got, []string{apptest.KeyA(1), apptest.KeyA(2), apptest.KeyA(3), apptest.KeyA(4)}) {
		t.Fatalf("card_wait queued_by any = %v", got)
	}
}

// TestMCPCardWaitRepos checks card_wait and card_list over several repositories: only ones the caller
// can access, every one of them when none is named, and card_wait interleaving them by queue time.
func TestMCPCardWaitRepos(t *testing.T) {
	fastWait(t)
	var tick atomic.Int64
	clock := func() time.Time {
		return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(tick.Add(1)) * time.Second)
	}
	path := filepath.Join(t.TempDir(), "cardout.db")
	st := apptest.OpenStoreAt(t, path, sqlstore.WithClock(clock))
	sess := mcpSession(t, mcpServerOn(t, st).URL)
	for _, u := range []string{"a", "b", "c"} {
		call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/" + u})
	}
	kb := func(id int) string { return "CO-" + apptest.RepoB + "-" + strconv.Itoa(id) }
	kc := "CO-" + apptest.RepoC + "-1"
	for _, repo := range []string{apptest.RepoA, apptest.RepoA, apptest.RepoA, apptest.RepoB, apptest.RepoB, apptest.RepoC} {
		call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": repo, "type": "task", "subject": "t", "ac": []string{"ok"}})
	}
	ctx := context.Background()
	human := core.Actor{Kind: "human", Name: "local"}
	for _, k := range []string{apptest.KeyA(1), kb(1), apptest.KeyA(2), kb(2), apptest.KeyA(3), kc} {
		if _, err := st.QueueCard(ctx, k, "", human); err != nil {
			t.Fatal(err)
		}
	}
	// apptest.RepoC moves to another workspace, out of the agent token's reach
	ws := &wsEnv{path: path}
	ws.addWorkspace(t, "acme", nil)
	ws.exec(t, "UPDATE repos SET workspace_id = (SELECT id FROM workspaces WHERE slug = 'acme') WHERE hash = ?", apptest.RepoC)

	keys := func(tool string, args map[string]any) []string {
		t.Helper()
		var out []string
		for _, c := range call[cardListOut](t, sess, tool, args).Cards {
			if !strings.HasPrefix(c.Key, "CO-"+c.Repo+"-") {
				t.Errorf("%s: %s carries repo %q", tool, c.Key, c.Repo)
			}
			out = append(out, c.Key)
		}
		return out
	}
	wait := func(kv ...any) []string {
		t.Helper()
		m := map[string]any{"timeout_seconds": 1}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return keys("card_wait", m)
	}

	interleaved := []string{apptest.KeyA(1), kb(1), apptest.KeyA(2), kb(2), apptest.KeyA(3)}
	for _, args := range [][]any{
		{"repos", []string{apptest.RepoA, apptest.RepoB}},
		{"repos", []string{apptest.RepoB, apptest.RepoA}},
		{"repo", apptest.RepoA, "repos", []string{apptest.RepoB, apptest.RepoA}},
		{},
		{"repos", []string{}},
	} {
		if got := wait(args...); !slices.Equal(got, interleaved) {
			t.Fatalf("card_wait %v = %v, want %v (interleaved by queue time)", args, got, interleaved)
		}
	}
	if got := wait("repo", apptest.RepoA); !slices.Equal(got, []string{apptest.KeyA(1), apptest.KeyA(2), apptest.KeyA(3)}) {
		t.Fatalf("card_wait repo = %v", got)
	}
	if got := wait("repos", []string{apptest.RepoB}, "exclude", []string{kb(1)}); !slices.Equal(got, []string{kb(2)}) {
		t.Fatalf("card_wait repos exclude = %v", got)
	}
	added := make(chan string, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		var c core.Card
		r, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/t/d"})
		if err == nil {
			c, err = st.CreateCard(ctx, core.NewCard{Repo: r.Hash, Type: "task", Subject: "t", AC: []string{"ok"}}, human)
		}
		if err == nil {
			_, err = st.QueueCard(ctx, c.Key, "", human)
		}
		if err != nil {
			t.Error(err)
		}
		added <- c.Key
	}()
	kd := <-added
	if got := wait("exclude", interleaved, "timeout_seconds", 5); len(got) != 1 || got[0] != kd {
		t.Fatalf("card_wait over every repository missed one registered mid-wait: %v", got)
	}
	callFail(t, sess, "card_wait", map[string]any{"repos": []string{apptest.RepoC}, "timeout_seconds": 1}, "not_found")
	callFail(t, sess, "card_wait", map[string]any{"repos": []string{apptest.RepoA, apptest.RepoC}, "timeout_seconds": 1}, "not_found")
	callFail(t, sess, "card_wait", map[string]any{"repos": make([]string, 101), "timeout_seconds": 1}, "invalid")

	concatenated := []string{apptest.KeyA(1), apptest.KeyA(2), apptest.KeyA(3), kb(1), kb(2)}
	if got := keys("card_list", map[string]any{"repos": []string{apptest.RepoA, apptest.RepoB}}); !slices.Equal(got, concatenated) {
		t.Fatalf("card_list repos = %v, want %v", got, concatenated)
	}
	if got, want := keys("card_list", map[string]any{}), append(concatenated, kd); !slices.Equal(got, want) {
		t.Fatalf("card_list every repository = %v, want %v", got, want)
	}
	if got := keys("card_list", map[string]any{"repo": apptest.RepoB}); !slices.Equal(got, []string{kb(1), kb(2)}) {
		t.Fatalf("card_list repo = %v", got)
	}
	callFail(t, sess, "card_list", map[string]any{"repos": []string{apptest.RepoA, apptest.RepoC}}, "invalid")
	callFail(t, sess, "card_list", map[string]any{"repos": make([]string, 101)}, "invalid")
}

// TestMCPCardIssue checks that card_get and card_wait hand an agent the linked GitHub issue, which its commits
// and pull request then reference, and null for a card with no issue.
func TestMCPCardIssue(t *testing.T) {
	fastWait(t)
	st := apptest.OpenStore(t)
	sess := mcpSession(t, mcpServerOn(t, st).URL)
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	ctx := context.Background()
	human := core.Actor{Kind: "human", Name: "local"}
	issue := core.Issue{Number: 12, URL: "https://github.com/octo/issues/issues/12"}
	if _, err := st.ImportIssues(ctx, apptest.RepoA, []core.NewIssue{{Issue: issue, Type: "task", Subject: "linked"}}, human); err != nil {
		t.Fatal(err)
	}
	call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "plain", "ac": []string{"ok"}})
	for _, k := range []string{apptest.KeyA(1), apptest.KeyA(2)} {
		if _, err := st.QueueCard(ctx, k, "", human); err != nil {
			t.Fatal(err)
		}
	}

	raw := func(key string) map[string]any {
		t.Helper()
		res := callTool(t, sess, "card_get", map[string]any{"key": key})
		if res.IsError {
			t.Fatalf("card_get %s: %s", key, resultText(res))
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

	cards := call[cardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1}).Cards
	if len(cards) != 2 || cards[0].Key != apptest.KeyA(1) || cards[1].Key != apptest.KeyA(2) {
		t.Fatalf("card_wait = %+v, want %s,%s", cards, apptest.KeyA(1), apptest.KeyA(2))
	}
	if cards[0].Issue == nil || *cards[0].Issue != issue || cards[1].Issue != nil {
		t.Fatalf("card_wait issues = %+v, %+v; want %+v, nil", cards[0].Issue, cards[1].Issue, issue)
	}
}

// TestMCPOutputWireTypes checks that the tools' structured output keeps its JSON types on the wire: numbers stay
// JSON numbers and strings stay strings, whatever the client SDK decodes them into.
func TestMCPOutputWireTypes(t *testing.T) {
	st := apptest.OpenStore(t)
	sess := mcpSession(t, mcpServerOn(t, st).URL)
	ctx := context.Background()
	human := core.Actor{Kind: "human", Name: "local"}
	out := func(name string, args map[string]any) map[string]any {
		t.Helper()
		res := callTool(t, sess, name, args)
		if res.IsError {
			t.Fatalf("%s: %s", name, resultText(res))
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

// waitersGauge reads cardout_mcp_waiters from srv's metrics.
func waitersGauge(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	res, err := http.Get(srv.URL + metricsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "cardout_mcp_waiters "); ok {
			return v
		}
	}
	t.Fatalf("no cardout_mcp_waiters in %s", b)
	return ""
}

// untilGauge waits for the waiters gauge to read want.
func untilGauge(t *testing.T, srv *httptest.Server, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if waitersGauge(t, srv) == want {
			return
		}
	}
	t.Fatalf("cardout_mcp_waiters = %s, want %s", waitersGauge(t, srv), want)
}

func TestMCPCardWaitCapAndDrain(t *testing.T) {
	fastWait(t)
	old := maxWaiters
	maxWaiters = 1
	t.Cleanup(func() { maxWaiters = old })
	d := &Drain{}
	srv := mcpServerOn(t, apptest.OpenStore(t), WithDrain(d))
	sess := mcpSession(t, srv.URL)
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	args := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 30}

	type result struct {
		out cardListOut
		d   time.Duration
	}
	done := make(chan result, 1)
	go func() {
		start := time.Now()
		res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "card_wait", Arguments: args})
		var out cardListOut
		if err == nil && !res.IsError {
			b, _ := json.Marshal(res.StructuredContent)
			err = json.Unmarshal(b, &out)
		}
		if err != nil || res.IsError {
			out.Cards = nil
		}
		done <- result{out, time.Since(start)}
	}()
	untilGauge(t, srv, "1")
	callFail(t, sess, "card_wait", args, "busy")

	d.Start()
	select {
	case r := <-done:
		if r.out.Cards == nil || len(r.out.Cards) != 0 {
			t.Fatalf("card_wait on drain = %+v, want an empty list", r.out)
		}
		if r.d > 10*time.Second {
			t.Fatalf("card_wait on drain took %v", r.d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("card_wait did not return on drain")
	}
	untilGauge(t, srv, "0")

	call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "t", "ac": []string{"ok"}})
	call[cardsOut](t, sess, "card_queue", map[string]any{"agent": "bot", "key": apptest.KeyA(1)})
	start := time.Now()
	out := call[cardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "queued_by": "any", "timeout_seconds": 30})
	if len(out.Cards) != 0 || time.Since(start) > time.Second {
		t.Fatalf("card_wait while draining = %+v after %v, want an empty list at once", out, time.Since(start))
	}
}

// TestMCPCardWaitCapsPerTokenAndWorkspace: one agent token holds at most maxTokenWaiters card_wait
// calls and one workspace at most maxWorkspaceWaiters, so neither takes every server-wide slot.
func TestMCPCardWaitCapsPerTokenAndWorkspace(t *testing.T) {
	fastWait(t)
	m := &mcpTools{st: apptest.OpenStore(t), drain: &Drain{}, waiters: new(atomic.Int64)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	as := func(ws, token int64) context.Context {
		return store.InWorkspace(withToken(ctx, &core.TokenAuth{AgentToken: core.AgentToken{ID: token, Workspace: ws}}), ws)
	}
	var held int64
	hold := func(ws, token int64, n int) {
		t.Helper()
		for range n {
			go func() { _, _ = m.wait(as(ws, token), cardWaitIn{TimeoutSeconds: maxWaitSeconds}) }()
		}
		held += int64(n)
		for end := time.Now().Add(5 * time.Second); m.waiters.Load() != held; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("waiters = %d, want %d", m.waiters.Load(), held)
			}
		}
	}
	busy := func(ws, token int64) {
		t.Helper()
		if _, err := m.wait(as(ws, token), cardWaitIn{TimeoutSeconds: 1}); core.CodeOf(err) != core.Busy {
			t.Fatalf("card_wait by token %d in workspace %d = %v, want busy", token, ws, err)
		}
	}
	if maxTokenWaiters >= maxWorkspaceWaiters || maxWorkspaceWaiters >= maxWaiters {
		t.Fatalf("caps %d/%d/%d do not narrow", maxTokenWaiters, maxWorkspaceWaiters, maxWaiters)
	}

	hold(1, 1, int(maxTokenWaiters))
	busy(1, 1)
	hold(1, 2, int(maxWorkspaceWaiters-maxTokenWaiters))
	busy(1, 3)
	hold(2, 4, 1)
	cancel()
	for end := time.Now().Add(5 * time.Second); m.waiters.Load() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waiters after cancel = %d", m.waiters.Load())
		}
	}
	m.slots.mu.Lock()
	defer m.slots.mu.Unlock()
	if len(m.slots.workspace) != 0 || len(m.slots.token) != 0 {
		t.Fatalf("slots after cancel = %v %v", m.slots.workspace, m.slots.token)
	}
}

// TestMCPCardWaitTokenlessHoldsEverySlot: calls without an agent token (local mode, the static
// bearer) all land in the default workspace and count only against the server-wide maxWaiters.
func TestMCPCardWaitTokenlessHoldsEverySlot(t *testing.T) {
	fastWait(t)
	m := &mcpTools{st: apptest.OpenStore(t), drain: &Drain{}, waiters: new(atomic.Int64)}
	ctx, cancel := context.WithCancel(store.InWorkspace(context.Background(), core.DefaultWorkspace))
	defer cancel()
	for range maxWaiters {
		go func() { _, _ = m.wait(ctx, cardWaitIn{TimeoutSeconds: maxWaitSeconds}) }()
	}
	for end := time.Now().Add(5 * time.Second); m.waiters.Load() != maxWaiters; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waiters = %d, want %d", m.waiters.Load(), maxWaiters)
		}
	}
	if _, err := m.wait(ctx, cardWaitIn{TimeoutSeconds: 1}); core.CodeOf(err) != core.Busy {
		t.Fatalf("card_wait past maxWaiters = %v, want busy", err)
	}
	cancel()
	for end := time.Now().Add(5 * time.Second); m.waiters.Load() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waiters after cancel = %d", m.waiters.Load())
		}
	}
}

func TestMCPCardWaitStop(t *testing.T) {
	fastWait(t)
	stop, stopNow := context.WithCancel(context.Background())
	defer stopNow()
	srv := httptest.NewUnstartedServer(nil)
	guard, err := hostGuard(newTestServer(zerolog.Nop(), apptest.OpenStore(t)), srv.Listener.Addr().String(), "", zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = securityHeaders(guard)
	srv.Config.BaseContext = func(net.Listener) context.Context { return context.WithValue(context.Background(), stopKey{}, stop) }
	srv.Start()
	t.Cleanup(srv.Close)
	sess := mcpSession(t, srv.URL)
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	time.AfterFunc(100*time.Millisecond, stopNow)
	start := time.Now()
	out := call[cardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": 30})
	if out.Cards == nil || len(out.Cards) != 0 || time.Since(start) > 10*time.Second {
		t.Fatalf("card_wait on stop = %+v after %v, want an empty list at once", out, time.Since(start))
	}
}

const initBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"0"}}}`

func mcpRequest(t *testing.T, method, url, host, session, body string) *http.Response {
	t.Helper()
	return mcpDo(t, http.DefaultClient, method, url, host, session, body)
}

func mcpDo(t *testing.T, c *http.Client, method, url, host, session, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s /mcp: %v", method, err)
	}
	return resp
}

// openSSE initializes a session over raw HTTP and opens its standalone SSE GET stream.
func openSSE(t *testing.T, c *http.Client, url string) (session string, stream *http.Response) {
	t.Helper()
	resp := mcpDo(t, c, http.MethodPost, url, "", "", initBody)
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	session = resp.Header.Get("Mcp-Session-Id")
	if resp.StatusCode != http.StatusOK || session == "" {
		t.Fatalf("initialize: status %d, session %q", resp.StatusCode, session)
	}
	resp = mcpDo(t, c, http.MethodPost, url, "", session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("initialized: status %d", resp.StatusCode)
	}
	stream = mcpDo(t, c, http.MethodGet, url, "", session, "")
	if stream.StatusCode != http.StatusOK || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("GET: status %d, content type %q", stream.StatusCode, stream.Header.Get("Content-Type"))
	}
	return session, stream
}

func TestMCPPostGetDelete(t *testing.T) {
	url := mcpServer(t).URL
	session, stream := openSSE(t, http.DefaultClient, url)

	resp := mcpRequest(t, http.MethodDelete, url, "", session, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE: status %d", resp.StatusCode)
	}
	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, stream.Body); done <- err }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SSE stream still open after DELETE")
	}
	stream.Body.Close()

	resp = mcpRequest(t, http.MethodPost, url, "", session, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("POST after DELETE: status %d, want 404", resp.StatusCode)
	}
}

func TestMCPIsExplicitRoute(t *testing.T) {
	url := mcpServer(t).URL
	resp := mcpRequest(t, http.MethodGet, url, "", "", "")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK || strings.Contains(string(body), "<html") {
		t.Fatalf("GET /mcp without session: status %d, body %q (served by NoRoute?)", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Error("security headers missing on /mcp")
	}
}

func TestMCPHostGuard(t *testing.T) {
	url := mcpServer(t).URL
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(url, "http://"))

	for _, host := range []string{"127.0.0.1", "localhost", "[::1]"} {
		resp := mcpRequest(t, http.MethodPost, url, host+":"+port, "", initBody)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("Host %s: status %d, want 200 (SDK and hostGuard must agree)", host, resp.StatusCode)
		}
	}
	for _, host := range []string{"evil.example:" + port, "127.0.0.1:1", "127.0.0.2:" + port} {
		resp := mcpRequest(t, http.MethodPost, url, host, "", initBody)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("Host %s: status %d, want 403", host, resp.StatusCode)
		}
	}

	req, _ := http.NewRequest(http.MethodPost, url+"/mcp", strings.NewReader(initBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Origin", "http://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign Origin: status %d, want 403", resp.StatusCode)
	}
}

func TestMCPShutdownWithOpenSSE(t *testing.T) {
	addrs := make(addrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, "127.0.0.1:0", newTestServer(zerolog.Nop(), apptest.OpenStore(t)), zerolog.New(addrs))
	}()

	var addr string
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	tr := &http.Transport{}
	_, stream := openSSE(t, &http.Client{Transport: tr}, "http://"+addr)
	defer stream.Body.Close()

	tr.CloseIdleConnections()
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil (graceful shutdown)", err)
		}
		if d := time.Since(start); d >= shutdownTimeout {
			t.Fatalf("shutdown took %v, want < %v", d, shutdownTimeout)
		}
	case <-time.After(shutdownTimeout + time.Second):
		t.Fatal("Run did not return with an open SSE stream")
	}
}

func TestMCPBodyCap(t *testing.T) {
	url := mcpServer(t).URL
	pad := strings.Repeat("x", mcpMaxBody)
	body := strings.Replace(initBody, `"capabilities":{}`, `"capabilities":{},"pad":"`+pad+`"`, 1)
	resp := mcpRequest(t, http.MethodPost, url, "", "", body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized POST: status %d, want 413", resp.StatusCode)
	}
}

// TestMCPSSEOutlivesReadTimeout is a guard, not a regression test that can go red:
// Go 1.27 net/http already clears the read deadline when it starts the background
// read, so the stream outlives ReadTimeout even without stopStreams lifting it.
func TestMCPSSEOutlivesReadTimeout(t *testing.T) {
	old := readTimeout
	readTimeout = 200 * time.Millisecond
	t.Cleanup(func() { readTimeout = old })

	addrs := make(addrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, "127.0.0.1:0", newTestServer(zerolog.Nop(), apptest.OpenStore(t)), zerolog.New(addrs))
	}()
	var addr string
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	tr := &http.Transport{}
	_, stream := openSSE(t, &http.Client{Transport: tr}, "http://"+addr)
	defer stream.Body.Close()

	closed := make(chan struct{})
	go func() { io.Copy(io.Discard, stream.Body); close(closed) }()
	select {
	case <-closed:
		t.Fatal("SSE stream ended within the read timeout window")
	case <-time.After(4 * readTimeout):
	}

	tr.CloseIdleConnections()
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil", err)
		}
		if d := time.Since(start); d >= shutdownTimeout {
			t.Fatalf("shutdown took %v, want < %v", d, shutdownTimeout)
		}
	case <-time.After(shutdownTimeout + time.Second):
		t.Fatal("Run did not return with an open SSE stream")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("SSE stream still open after shutdown")
	}
}

// An agent's own merged pull request still marks its card merged, and no MCP caller can close it after.
func TestMCPMergedCardStaysForHumans(t *testing.T) {
	st := apptest.OpenStore(t)
	sess := mcpSession(t, mcpServerOn(t, st, WithReader(apptest.NewReader())).URL)
	ctx := context.Background()
	k := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude", "key": apptest.KeyA(1)}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "claude", "name": "cardout", "url": "https://example.invalid/cmj/cardout"})
	call[core.Card](t, sess, "card_file", map[string]any{"agent": "claude", "repo": apptest.RepoA, "type": "task", "subject": "t", "ac": []string{"a"}})
	if _, err := st.QueueCard(ctx, apptest.KeyA(1), "", localActor); err != nil {
		t.Fatal(err)
	}
	tok := call[pickOut](t, sess, "card_pick", k()).PickToken
	for _, to := range []string{"planning", "processing", "verifying"} {
		call[core.Card](t, sess, "card_status", k("pick_token", tok, "to", to, "text", to))
	}
	c := call[core.Card](t, sess, "card_pass", k("pick_token", tok, "text", "green"))

	res, err := st.MergeCheck(ctx, apptest.RepoA, core.MergeScan{Landed: []core.Landing{{Key: apptest.KeyA(1), Base: c.VerifyBase}}, Checked: []string{apptest.KeyA(1)}}, core.System)
	if err != nil || !slices.Equal(res.Merged, []string{apptest.KeyA(1)}) {
		t.Fatalf("merge check = %+v, %v", res, err)
	}
	callFail(t, sess, "card_close", k("pick_token", tok, "text", "tidy"), "forbidden")
	callFail(t, sess, "card_pick", k(), "forbidden")
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": apptest.KeyA(1)}); got.Status != "merged" {
		t.Fatalf("status = %s", got.Status)
	}
	_, err = st.CloseMerged(ctx, apptest.RepoA, "tidy", core.Actor{Kind: "agent", Name: "claude"})
	if core.CodeOf(err) != core.Forbidden {
		t.Fatalf("agent bulk close err = %v", err)
	}
}

func TestMCPCardAgentModel(t *testing.T) {
	fastWait(t)
	sess := mcpSession(t, mcpServer(t).URL)
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude-run-1"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	codex := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "for codex",
		"ac", []string{"ok"}, "for_agent", "codex", "model", "gpt-5.1-codex"))
	if codex.Agent == nil || *codex.Agent != "codex" || codex.Model == nil || *codex.Model != "gpt-5.1-codex" {
		t.Fatalf("card_file agent, model = %v, %v", codex.Agent, codex.Model)
	}
	plain := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "anyone", "ac", []string{"ok"}))
	if plain.Agent != nil || plain.Model != nil {
		t.Fatalf("card_file without agent or model = %v, %v", plain.Agent, plain.Model)
	}
	node := call[core.Node](t, sess, "card_file_tree", with("repo", apptest.RepoA, "root", map[string]any{
		"type": "story", "subject": "s", "children": []map[string]any{
			{"type": "task", "subject": "for claude", "ac": []string{"ok"}, "for_agent": "claude", "model": "haiku"},
		},
	}))
	if c := node.Children[0].Card; c.Agent == nil || *c.Agent != "claude" || c.Model == nil || *c.Model != "haiku" {
		t.Fatalf("card_file_tree agent, model = %v, %v", c.Agent, c.Model)
	}
	callFail(t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "x", "for_agent", "not valid"), "invalid")
	callFail(t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "x", "model", "bad model"), "invalid")

	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": codex.Key}); got.Agent == nil || *got.Agent != "codex" {
		t.Fatalf("card_get agent = %v", got.Agent)
	}
	listed := call[cardListOut](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": "for codex"})
	if len(listed.Cards) != 1 || listed.Cards[0].Model == nil || *listed.Cards[0].Model != "gpt-5.1-codex" {
		t.Fatalf("card_list = %+v", listed.Cards)
	}

	for _, k := range []string{codex.Key, plain.Key, apptest.KeyA(4)} {
		call[cardsOut](t, sess, "card_queue", with("key", k))
	}
	wait := func(agent string) []string {
		t.Helper()
		m := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "queued_by": "any"}
		if agent != "" {
			m["agent"] = agent
		}
		var keys []string
		for _, c := range call[cardListOut](t, sess, "card_wait", m).Cards {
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
	callFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "agent": strings.Repeat("a", core.MaxAgentName+1)}, "invalid")

	callFail(t, sess, "card_pick", with("key", codex.Key), "forbidden")
	callFail(t, sess, "card_pick", map[string]any{"agent": "codex-1", "key": codex.Key}, "forbidden")
	callFail(t, sess, "card_pick", map[string]any{"agent": "codex-1", "key": codex.Key, "model": "gpt-5.1"}, "forbidden")
	if c := call[core.Card](t, sess, "card_pick", map[string]any{"agent": "codex-1", "key": codex.Key, "model": "openai/gpt-5.1-codex"}); c.Pick == nil {
		t.Fatalf("codex pick = %+v", c)
	}
}

// TestMCPCardWaitModel checks card_wait's model filter: with model, only cards whose model it
// matches or with no model; without it, every card as before.
func TestMCPCardWaitModel(t *testing.T) {
	fastWait(t)
	sess := mcpSession(t, mcpServer(t).URL)
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude-run-1"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	opus := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "opus", "ac", []string{"ok"}, "model", "opus"))
	codex := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "codex", "ac", []string{"ok"}, "model", "gpt-5.1-codex"))
	plain := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "anyone", "ac", []string{"ok"}))
	for _, k := range []string{opus.Key, codex.Key, plain.Key} {
		call[cardsOut](t, sess, "card_queue", with("key", k))
	}
	wait := func(model string) []string {
		t.Helper()
		m := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "queued_by": "any"}
		if model != "" {
			m["model"] = model
		}
		var keys []string
		for _, c := range call[cardListOut](t, sess, "card_wait", m).Cards {
			keys = append(keys, c.Key)
		}
		return keys
	}
	for _, tc := range []struct {
		model string
		want  []string
	}{
		{"", []string{opus.Key, codex.Key, plain.Key}},
		{"claude-opus-5-5", []string{opus.Key, plain.Key}},
		{" Claude-Opus-5-5 ", []string{opus.Key, plain.Key}},
		{"openai/gpt-5.1-codex", []string{codex.Key, plain.Key}},
		{"gpt-5.1", []string{plain.Key}},
		{"claude-sonnet-4-5", []string{plain.Key}},
	} {
		if got := wait(tc.model); !slices.Equal(got, tc.want) {
			t.Errorf("card_wait model %q = %v, want %v", tc.model, got, tc.want)
		}
	}
	callFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "model": "bad model"}, "invalid")
	callFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "model": strings.Repeat("a", core.MaxModel+1)}, "invalid")
}

func TestMCPCardLinkStackedOn(t *testing.T) {
	fastWait(t)
	sess := mcpSession(t, mcpServer(t).URL)
	const agent = "claude-run-1"
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	base := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "base", "ac", []string{"ok"}))
	top := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "top", "ac", []string{"ok"}))
	call[cardsOut](t, sess, "card_queue", with("key", top.Key))
	tok := call[pickOut](t, sess, "card_pick", with("key", top.Key)).PickToken
	link := func(kv ...any) map[string]any {
		return with(append([]any{"key", top.Key, "pick_token", tok}, kv...)...)
	}

	callFail(t, sess, "card_link", link("stacked_on", top.Key), "invalid")
	callFail(t, sess, "card_link", link("stacked_on", apptest.KeyA(99)), "not_found")
	callFail(t, sess, "card_link", map[string]any{"agent": "other", "key": top.Key, "pick_token": tok, "stacked_on": base.Key}, "forbidden")

	c := call[core.Card](t, sess, "card_link", link("stacked_on", base.Key))
	if c.StackedOn == nil || *c.StackedOn != base.Key || c.Activity[len(c.Activity)-1].Text != "Stacked on "+base.Key {
		t.Fatalf("card_link stacked_on = %v, %+v", c.StackedOn, c.Activity[len(c.Activity)-1])
	}
	if c := call[core.Card](t, sess, "card_link", link("branch", "feat/top")); c.StackedOn == nil || *c.StackedOn != base.Key {
		t.Fatalf("card_link branch only changed stacked_on to %v", c.StackedOn)
	}
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": top.Key}); got.StackedOn == nil || *got.StackedOn != base.Key {
		t.Fatalf("card_get stackedOn = %v", got.StackedOn)
	}
	listed := call[struct {
		Cards []map[string]any `json:"cards"`
	}](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": "top"})
	if len(listed.Cards) != 1 || listed.Cards[0]["stackedOn"] != base.Key {
		t.Fatalf("card_list stackedOn = %+v", listed.Cards)
	}

	c = call[core.Card](t, sess, "card_link", link("stacked_on", "", "pr", "https://github.com/cmj/cardout/pull/8"))
	if c.StackedOn != nil || c.PR == nil || c.Branch == nil || *c.Branch != "feat/top" {
		t.Fatalf("card_link clear = %+v", c)
	}
	listed = call[struct {
		Cards []map[string]any `json:"cards"`
	}](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": "top"})
	if v, ok := listed.Cards[0]["stackedOn"]; !ok || v != nil {
		t.Fatalf("card_list cleared stackedOn = %v, present %v", v, ok)
	}
}

// TestMCPCardConvert: card_convert takes the REST endpoint's type, mode and dry run; a dry run
// writes nothing and reports what the conversion then does.
func TestMCPCardConvert(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	call[core.Node](t, sess, "card_file_tree", with("repo", apptest.RepoA, "root", map[string]any{
		"type": "story", "subject": "story",
		"children": []any{map[string]any{"type": "task", "subject": "child", "ac": []string{"done"}}},
	})) // 1 story ─ 2 task
	conv := func(kv ...any) map[string]any { return with(append([]any{"key", apptest.KeyA(1)}, kv...)...) }

	plan := call[core.Conversion](t, sess, "card_convert", conv("type", "epic", "mode", "wrap", "dry_run", true))
	if !plan.DryRun || plan.Repo != apptest.RepoA || plan.Key != apptest.KeyA(1) || len(plan.Changes) != 3 {
		t.Fatalf("dry run = %+v", plan)
	}
	if c := call[core.Card](t, sess, "card_get", map[string]any{"key": apptest.KeyA(1)}); c.Type != "story" {
		t.Fatalf("dry run converted %s to %s", apptest.KeyA(1), c.Type)
	}
	done := call[core.Conversion](t, sess, "card_convert", conv("type", "epic", "mode", "wrap"))
	plan.DryRun = false
	if !reflect.DeepEqual(done, plan) {
		t.Fatalf("conversion = %+v, dry run said %+v", done, plan)
	}
	if c := call[core.Card](t, sess, "card_get", map[string]any{"key": apptest.KeyA(2)}); c.Parent == nil || *c.Parent != apptest.KeyA(3) {
		t.Fatalf("task after wrap = %v", c.Parent)
	}
	if c := call[core.Card](t, sess, "card_get", map[string]any{"key": "CO-1"}); c.Type != "epic" ||
		c.Activity[len(c.Activity)-1].Actor.Name != "claude" {
		t.Fatalf("converted card = %s, %+v", c.Type, c.Activity[len(c.Activity)-1])
	}

	callFail(t, sess, "card_convert", conv("type", "story"), "invalid")
	callFail(t, sess, "card_convert", conv("type", "story", "mode", "wrap"), "invalid")
	callFail(t, sess, "card_convert", conv("type", "epic"), "invalid")
	callFail(t, sess, "card_convert", map[string]any{"agent": " ", "key": apptest.KeyA(1), "type": "story"}, "invalid")
	callFail(t, sess, "card_convert", with("key", apptest.KeyA(99), "type", "task"), "not_found")
	call[cardsOut](t, sess, "card_queue", with("key", apptest.KeyA(2)))
	call[pickOut](t, sess, "card_pick", with("key", apptest.KeyA(2)))
	res := callTool(t, sess, "card_convert", with("key", apptest.KeyA(3), "type", "task", "mode", "detach", "dry_run", true))
	if !res.IsError || !strings.HasPrefix(resultText(res), "forbidden: ") || !strings.Contains(resultText(res), apptest.KeyA(2)) {
		t.Fatalf("convert above a picked card = %v %q, want forbidden naming %s", res.IsError, resultText(res), apptest.KeyA(2))
	}
}

// TestMCPDependsOn: A ranks before B but depends on it; the server dispatches B first.
func TestMCPDependsOn(t *testing.T) {
	fastWait(t)
	st := apptest.OpenStore(t)
	sess := mcpSession(t, mcpServerOn(t, st, WithReader(apptest.NewReader())).URL)
	const agent = "claude-run-1"
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	b := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "base", "ac", []string{"ok"}))
	a := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "after", "ac", []string{"ok"}, "depends_on", []string{b.Key}))
	if !slices.Equal(a.DependsOn, []string{b.Key}) {
		t.Fatalf("card_file depends_on = %v", a.DependsOn)
	}
	callFail(t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "x", "depends_on", []string{apptest.KeyA(99)}), "not_found")
	if _, err := st.MoveCard(context.Background(), a.Key, core.Target{Before: b.Key}, core.Actor{Kind: "human", Name: "ada"}); err != nil {
		t.Fatal(err)
	}
	call[cardsOut](t, sess, "card_queue", with("key", a.Key))
	call[cardsOut](t, sess, "card_queue", with("key", b.Key))

	wait := func() []string {
		t.Helper()
		out := call[cardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "queued_by": "any"})
		var keys []string
		for _, c := range out.Cards {
			keys = append(keys, c.Key)
		}
		return keys
	}
	if got := wait(); !slices.Equal(got, []string{b.Key}) {
		t.Fatalf("card_wait = %v, want only %s", got, b.Key)
	}
	callFail(t, sess, "card_pick", with("key", a.Key), "forbidden")
	got := call[core.Card](t, sess, "card_get", map[string]any{"key": a.Key})
	if got.Rank >= call[core.Card](t, sess, "card_get", map[string]any{"key": b.Key}).Rank || !slices.Equal(got.WaitingOn, []string{b.Key}) {
		t.Fatalf("card_get = rank %d, waitingOn %v", got.Rank, got.WaitingOn)
	}
	listed := call[struct {
		Cards []map[string]any `json:"cards"`
	}](t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "q": "after"})
	if len(listed.Cards) != 1 || fmt.Sprint(listed.Cards[0]["dependsOn"]) != "["+b.Key+"]" || fmt.Sprint(listed.Cards[0]["waitingOn"]) != "["+b.Key+"]" {
		t.Fatalf("card_list = %+v", listed.Cards)
	}

	tok := call[pickOut](t, sess, "card_pick", with("key", b.Key)).PickToken
	held := func(kv ...any) map[string]any { return with(append([]any{"key", b.Key, "pick_token", tok}, kv...)...) }
	for _, to := range []string{"planning", "processing", "verifying"} {
		call[core.Card](t, sess, "card_status", held("to", to, "text", "go"))
	}
	if got := wait(); got != nil {
		t.Fatalf("card_wait before the pass = %v", got)
	}
	call[core.Card](t, sess, "card_pass", held("text", "ok"))
	if got := wait(); !slices.Equal(got, []string{a.Key}) {
		t.Fatalf("card_wait after the pass = %v, want %s", got, a.Key)
	}
	call[pickOut](t, sess, "card_pick", with("key", a.Key))
}

// TestMCPDependsOnClosedAfterMerge: a dependency merged, or passed, and then closed frees the card
// waiting on it for card_wait and card_pick; one closed having neither passed nor merged keeps its
// card waiting.
func TestMCPDependsOnClosedAfterMerge(t *testing.T) {
	fastWait(t)
	st := apptest.OpenStore(t)
	ctx := context.Background()
	sess := mcpSession(t, mcpServerOn(t, st, WithReader(apptest.NewReader())).URL)
	const agent = "claude-run-1"
	ada := core.Actor{Kind: "human", Name: "ada"}
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	file := func(subject string, deps ...string) core.Card {
		return call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", subject, "ac", []string{"ok"}, "depends_on", deps))
	}
	merged := file("merged base")
	passed := file("passed base")
	dropped := file("dropped base")
	after := file("after merged", merged.Key)
	afterPassed := file("after passed", passed.Key)
	stuck := file("after dropped", dropped.Key)
	for _, c := range []core.Card{merged, passed, after, afterPassed, stuck} {
		call[cardsOut](t, sess, "card_queue", with("key", c.Key))
	}

	pass := func(key string) core.Card {
		tok := call[pickOut](t, sess, "card_pick", with("key", key)).PickToken
		held := func(kv ...any) map[string]any {
			return with(append([]any{"key", key, "pick_token", tok}, kv...)...)
		}
		for _, to := range []string{"planning", "processing", "verifying"} {
			call[core.Card](t, sess, "card_status", held("to", to, "text", "go"))
		}
		return call[core.Card](t, sess, "card_pass", held("text", "ok"))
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

	out := call[cardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "queued_by": "any"})
	var keys []string
	for _, c := range out.Cards {
		keys = append(keys, c.Key)
	}
	if !slices.Equal(keys, []string{after.Key, afterPassed.Key}) {
		t.Fatalf("card_wait = %v, want only %s and %s", keys, after.Key, afterPassed.Key)
	}
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": afterPassed.Key}); len(got.WaitingOn) > 0 || len(got.ClosedDeps) > 0 {
		t.Fatalf("%s: waitingOn = %v, closedDeps = %v", afterPassed.Key, got.WaitingOn, got.ClosedDeps)
	}
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": stuck.Key}); !slices.Equal(got.ClosedDeps, []string{dropped.Key}) {
		t.Fatalf("closedDeps of %s = %v", stuck.Key, got.ClosedDeps)
	}
	callFail(t, sess, "card_pick", with("key", stuck.Key), "forbidden")
	call[pickOut](t, sess, "card_pick", with("key", after.Key))
	call[pickOut](t, sess, "card_pick", with("key", afterPassed.Key))
}

func TestMCPCardLinkDependsOn(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	const agent = "claude-run-1"
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	base := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "base", "ac", []string{"ok"}))
	top := call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "top", "ac", []string{"ok"}))
	call[cardsOut](t, sess, "card_queue", with("key", top.Key))
	tok := call[pickOut](t, sess, "card_pick", with("key", top.Key)).PickToken
	link := func(kv ...any) map[string]any {
		return with(append([]any{"key", top.Key, "pick_token", tok}, kv...)...)
	}
	callFail(t, sess, "card_link", link(), "invalid")
	callFail(t, sess, "card_link", link("depends_on", []string{top.Key}), "invalid")
	callFail(t, sess, "card_link", with("key", top.Key, "pick_token", "nope", "depends_on", []string{base.Key}), "forbidden")
	c := call[core.Card](t, sess, "card_link", link("depends_on", []string{base.Key}, "branch", "feat/top"))
	if !slices.Equal(c.DependsOn, []string{base.Key}) || c.Branch == nil || *c.Branch != "feat/top" {
		t.Fatalf("card_link depends_on = %v, branch %v", c.DependsOn, c.Branch)
	}
	if c = call[core.Card](t, sess, "card_link", link("branch", "feat/top2")); !slices.Equal(c.DependsOn, []string{base.Key}) {
		t.Fatalf("card_link branch only changed depends_on to %v", c.DependsOn)
	}
	if c = call[core.Card](t, sess, "card_link", link("depends_on", []string{})); len(c.DependsOn) != 0 {
		t.Fatalf("card_link clear = %v", c.DependsOn)
	}

	tree := call[core.Node](t, sess, "card_file_tree", with("repo", apptest.RepoA, "root", map[string]any{
		"type": "story", "subject": "s", "children": []map[string]any{{"type": "task", "subject": "t", "depends_on": []string{base.Key}}},
	}))
	if !slices.Equal(tree.Children[0].Card.DependsOn, []string{base.Key}) {
		t.Fatalf("card_file_tree depends_on = %v", tree.Children[0].Card.DependsOn)
	}
}

func TestMCPRunReport(t *testing.T) {
	srv := mcpServer(t)
	sess := mcpSession(t, srv.URL)
	const agent = "claude-run"
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": agent, "url": "https://example.invalid/t/a"})
	c := call[core.Card](t, sess, "card_file", map[string]any{"agent": agent, "repo": apptest.RepoA, "type": "task", "subject": "s", "ac": []string{"ok"}})
	report := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent, "repo": apptest.RepoA, "reason": "backlog empty"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}

	r := call[core.RunReport](t, sess, "run_report", report("run", "nightly", "text", "## Run\n\n- one card",
		"cards", []map[string]any{{"key": c.Key, "outcome": "blocked", "reason": "needs a human"}}))
	want := []core.RunCard{{Key: c.Key, Outcome: "blocked", Reason: "needs a human"}}
	if r.ID == 0 || r.Run != "nightly" || r.Agent != agent || r.Reason != "backlog empty" || r.Text != "## Run\n\n- one card" || !slices.Equal(r.Cards, want) {
		t.Fatalf("run_report = %+v", r)
	}
	if r := call[core.RunReport](t, sess, "run_report", report()); r.Run != agent || len(r.Cards) != 0 {
		t.Fatalf("run_report without run or cards = %+v", r)
	}

	callFail(t, sess, "run_report", report("repo", "0000000F"), "not_found")
	callFail(t, sess, "run_report", report("text", strings.Repeat("x", core.MaxRunText+1)), "invalid")
	many := make([]map[string]any, core.MaxRunCards+1)
	for i := range many {
		many[i] = map[string]any{"key": c.Key, "outcome": "landed"}
	}
	callFail(t, sess, "run_report", report("cards", many), "invalid")
	callFail(t, sess, "run_report", report("reason", ""), "invalid")
	callFail(t, sess, "run_report", report("agent", ""), "invalid")
	callFail(t, sess, "run_report", report("cards", []map[string]any{{"key": "CO-" + apptest.RepoB + "-1", "outcome": "landed"}}), "invalid")

	res, err := http.Get(srv.URL + "/api/v1/repos/" + apptest.RepoA + "/runs?limit=1")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var listed struct {
		Runs []core.RunReport `json:"runs"`
	}
	if err := json.NewDecoder(res.Body).Decode(&listed); err != nil || res.StatusCode != http.StatusOK ||
		len(listed.Runs) != 1 || listed.Runs[0].Run != agent {
		t.Fatalf("GET runs = %d %+v, %v", res.StatusCode, listed, err)
	}
}

func TestMCPShortKey(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	kb := func(id int) string { return "CO-" + apptest.RepoB + "-" + fmt.Sprint(id) }
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "A", "url": "https://example.invalid/t/a"})
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "B", "url": "https://example.invalid/t/b"})
	for _, repo := range []string{apptest.RepoA, apptest.RepoA, apptest.RepoB} {
		call[core.Card](t, sess, "card_file", map[string]any{"agent": "a", "repo": repo, "type": "task", "subject": "t", "ac": []string{"ok"}})
	}

	got := call[core.Card](t, sess, "card_get", map[string]any{"key": "CO-2"})
	if got.Key != apptest.KeyA(2) || got.ShortKey != "CO-2" {
		t.Fatalf("card_get CO-2 = %s (%s), want %s (CO-2)", got.Key, got.ShortKey, apptest.KeyA(2))
	}
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": "CO-1", "repo": apptest.RepoB}); got.Key != kb(1) {
		t.Fatalf("card_get CO-1 in %s = %s, want %s", apptest.RepoB, got.Key, kb(1))
	}
	if got := call[core.Node](t, sess, "card_tree", map[string]any{"key": "CO-2"}); got.Card.Key != apptest.KeyA(2) {
		t.Fatalf("card_tree CO-2 = %s, want %s", got.Card.Key, apptest.KeyA(2))
	}
	res := callTool(t, sess, "card_get", map[string]any{"key": "CO-1"})
	if text := resultText(res); !res.IsError || !strings.HasPrefix(text, "invalid: ") || !strings.Contains(text, apptest.KeyA(1)) || !strings.Contains(text, kb(1)) {
		t.Fatalf("card_get CO-1 = %q, want invalid naming %s and %s", text, apptest.KeyA(1), kb(1))
	}
	callFail(t, sess, "card_get", map[string]any{"key": "CO-9"}, "not_found")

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
	if cards := call[cardsOut](t, sess, "card_queue", short).Cards; len(cards) != 1 || cards[0].Key != apptest.KeyA(1) {
		t.Fatalf("card_queue CO-1 = %+v", cards)
	}
	picked := call[pickOut](t, sess, "card_pick", short)
	if picked.Key != apptest.KeyA(1) || picked.ShortKey != "CO-1" || picked.PickToken == "" {
		t.Fatalf("card_pick CO-1 = %s (%s), token set %v", picked.Key, picked.ShortKey, picked.PickToken != "")
	}
	tok := picked.PickToken
	call[core.Card](t, sess, "card_status", with("pick_token", tok, "to", "planning", "text", "plan"))
	call[core.Card](t, sess, "card_comment", with("pick_token", tok, "text", "note"))
	call[core.Card](t, sess, "card_renew", with("pick_token", tok))
	if c := call[core.Card](t, sess, "card_link", with("pick_token", tok, "branch", "feat/short")); c.Key != apptest.KeyA(1) || c.Branch == nil || *c.Branch != "feat/short" {
		t.Fatalf("card_link CO-1 = %+v", c)
	}
	if c := call[core.Card](t, sess, "card_release", with("pick_token", tok)); c.Key != apptest.KeyA(1) || c.Pick != nil {
		t.Fatalf("card_release CO-1 = %+v", c)
	}
	full := call[core.Card](t, sess, "card_get", map[string]any{"key": apptest.KeyA(1)})
	if full.Status != "planning" || full.Activity[len(full.Activity)-1].Kind != "release" {
		t.Fatalf("card %s after short-key holder calls: status %s, activity %+v", apptest.KeyA(1), full.Status, full.Activity)
	}
}

// TestMCPRepoSyncLocalRules: with no .cardout.yaml on the default branch, repo_sync says so and
// takes rules_yaml as the agent's rules; a pushed file takes over again.
func TestMCPRepoSyncLocalRules(t *testing.T) {
	rd := apptest.NewReader()
	const url = "https://github.com/cmj/cardout"
	sess := mcpSession(t, mcpServerWith(t, rd).URL)
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": url})

	synced := call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA})
	if synced.Source != "remote" || synced.RulesFile != "missing" || synced.Repo.ReadStatus != "ok" {
		t.Fatalf("repo_sync without a file = %+v", synced)
	}
	synced = call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "claude-x-1", "repo": apptest.RepoA,
		"rules_yaml": "version: 1\nverify:\n  - from local\n"})
	if synced.Source != "agent" || synced.RulesFile != "missing" || !slices.Equal(synced.Rules.Verify, []string{"from local"}) ||
		synced.Repo.ReadStatus != "ok" || synced.Repo.RulesSource == nil || *synced.Repo.RulesSource != "agent" ||
		synced.Repo.RulesSyncedBy == nil || *synced.Repo.RulesSyncedBy != "claude-x-1" || synced.Repo.RulesSyncedAt == nil {
		t.Fatalf("repo_sync with local rules = %+v", synced)
	}
	// A later sync without rules_yaml keeps them: the server's read finds no file.
	synced = call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA})
	if synced.Source != "agent" || synced.RulesFile != "missing" || !slices.Equal(synced.Rules.Verify, []string{"from local"}) {
		t.Fatalf("repo_sync after local rules = %+v", synced)
	}

	rd.SetFile(url, "version: 1\nverify:\n  - from remote\n")
	synced = call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA,
		"rules_yaml": "version: 1\nverify:\n  - from local\n"})
	if synced.Source != "remote" || synced.RulesFile != "present" || !slices.Equal(synced.Rules.Verify, []string{"from remote"}) {
		t.Fatalf("repo_sync with a pushed file = %+v", synced)
	}
	rd.DropFile(url)
	synced = call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA})
	if synced.Source != "remote" || synced.RulesFile != "missing" || len(synced.Rules.Verify) != 0 {
		t.Fatalf("repo_sync after the file was removed = %+v", synced)
	}
}

// TestMCPRepoSyncHomeDefaults: defaults_yaml lies under the repository's .cardout.yaml key by key,
// the response names each key's source, and a sync without it answers as before and clears them.
func TestMCPRepoSyncHomeDefaults(t *testing.T) {
	rd := apptest.NewReader()
	const url = "https://github.com/cmj/cardout"
	sess := mcpSession(t, mcpServerWith(t, rd).URL)
	call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": url})
	const home = "version: 1\nverify:\n  - make test\nagents:\n  parallel: 5\n  language: zh-TW\n  merge_method: squash\n"

	before := callTool(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA})
	if strings.Contains(resultText(before), `"sources"`) {
		t.Fatalf("repo_sync without defaults_yaml names sources: %s", resultText(before))
	}

	// Home defaults only: the built-in defaults plus the home file.
	synced := call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "claude-x-1", "repo": apptest.RepoA, "defaults_yaml": home})
	if synced.Rules.Parallel != 5 || synced.Rules.Language != "zh-TW" || !slices.Equal(synced.Rules.Verify, []string{"make test"}) ||
		synced.Sources["agents.parallel"] != "home" || synced.Sources["git.trailer"] != "built-in" {
		t.Fatalf("repo_sync with home defaults = %+v", synced)
	}
	rules := call[repoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA})
	if rules.Parallel != 5 || rules.Sources["agents.language"] != "home" || rules.MergeMethod != "squash" ||
		rules.Sources["agents.merge_method"] != "home" {
		t.Fatalf("repo_rules under home defaults = %+v", rules)
	}

	// The local file sent as rules_yaml, with no file on the default branch, is the repo layer too.
	synced = call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "claude-x-1", "repo": apptest.RepoA, "defaults_yaml": home,
		"rules_yaml": "version: 1\nagents:\n  parallel: 1\n"})
	if synced.Source != "agent" || synced.Rules.Parallel != 1 || synced.Rules.Language != "zh-TW" || synced.Sources["agents.parallel"] != "repo" {
		t.Fatalf("repo_sync with local rules and home defaults = %+v", synced)
	}

	// Both: the repository file wins key by key, its list replaces the home one.
	rd.SetFile(url, "version: 1\nverify:\n  - go test ./...\nagents:\n  parallel: 2\n  merge_method: merge\n")
	synced = call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "claude-x-1", "repo": apptest.RepoA, "defaults_yaml": home})
	if synced.Rules.Parallel != 2 || synced.Rules.Language != "zh-TW" || !slices.Equal(synced.Rules.Verify, []string{"go test ./..."}) ||
		synced.Sources["agents.parallel"] != "repo" || synced.Sources["verify"] != "repo" || synced.Sources["agents.language"] != "home" ||
		synced.Rules.MergeMethod != "merge" || synced.Sources["agents.merge_method"] != "repo" {
		t.Fatalf("repo_sync with both = %+v", synced)
	}

	// inherit: false leaves the home defaults out.
	rd.SetFile(url, "version: 1\ninherit: false\nagents:\n  parallel: 2\n")
	synced = call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "claude-x-1", "repo": apptest.RepoA, "defaults_yaml": home})
	if synced.Rules.Parallel != 2 || synced.Rules.Language != "" || len(synced.Rules.Verify) != 0 || synced.Sources["agents.language"] != "built-in" {
		t.Fatalf("repo_sync with inherit: false = %+v", synced)
	}

	// Bad home defaults: invalid, naming the file and the key, and the rules stay.
	res := callTool(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "defaults_yaml": "version: 1\nagents:\n  parallel: 99\n"})
	if !res.IsError || !strings.HasPrefix(resultText(res), "invalid: defaults_yaml (the agent's ~/.cardout.yaml or ~/.cardout.yml): agents.parallel") {
		t.Fatalf("bad defaults: %q", resultText(res))
	}

	// A bad merge_method is invalid and names the key.
	res = callTool(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "defaults_yaml": "version: 1\nagents:\n  merge_method: ff\n"})
	if !res.IsError || !strings.HasPrefix(resultText(res), "invalid: defaults_yaml (the agent's ~/.cardout.yaml or ~/.cardout.yml): agents.merge_method") {
		t.Fatalf("bad merge_method: %q", resultText(res))
	}

	// A sync without defaults_yaml, as an older skill makes, answers exactly as before and clears them.
	rd.SetFile(url, "version: 1\nagents:\n  parallel: 2\n")
	call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "defaults_yaml": home})
	synced = call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA})
	if synced.Sources != nil || synced.Rules.Language != "" || synced.Rules.Parallel != 2 || len(synced.Rules.Verify) != 0 {
		t.Fatalf("repo_sync without defaults = %+v", synced)
	}
	if rules := call[repoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA}); rules.Sources != nil {
		t.Fatalf("repo_rules after clearing = %+v", rules)
	}
}

// TestMCPRoutine files routine tasks with card_file and card_file_tree, reads routine and round
// back on every card the tools return, and refuses routine on anything but a task.
func TestMCPRoutine(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude-run-1"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))

	raw := call[map[string]any](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "weekly", "ac", []string{"ok"}, "routine", true))
	if raw["routine"] != true || raw["round"] != float64(0) {
		t.Fatalf("card_file routine, round = %v, %v", raw["routine"], raw["round"])
	}
	plain := call[map[string]any](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "once", "ac", []string{"ok"}))
	if plain["routine"] != false || plain["round"] != float64(0) {
		t.Fatalf("card_file without routine = %v, %v", plain["routine"], plain["round"])
	}
	key := raw["key"].(string)
	if got := call[map[string]any](t, sess, "card_get", map[string]any{"key": key}); got["routine"] != true || got["round"] != float64(0) {
		t.Fatalf("card_get routine, round = %v, %v", got["routine"], got["round"])
	}

	node := call[core.Node](t, sess, "card_file_tree", with("repo", apptest.RepoA, "root", map[string]any{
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
	tree := call[map[string]any](t, sess, "card_tree", map[string]any{"key": story.Children[0].Card.Key})
	if c := tree["card"].(map[string]any); c["routine"] != true || c["round"] != float64(0) {
		t.Fatalf("card_tree routine, round = %v, %v", c["routine"], c["round"])
	}

	callFail(t, sess, "card_file", with("repo", apptest.RepoA, "type", "bug", "subject", "b", "routine", true), "invalid")
	callFail(t, sess, "card_file_tree", with("repo", apptest.RepoA, "root", map[string]any{
		"type": "story", "subject": "s", "routine": true,
	}), "invalid")
	callFail(t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"ok"}, "depends_on", []string{key}), "invalid")
}

// TestMCPRepoRulesNeedsRelink: a repository a workspace import brought in without a token or
// an installation says so in repo_rules until the server first reads it.
func TestMCPRepoRulesNeedsRelink(t *testing.T) {
	ctx := context.Background()
	const url = "https://github.com/cmj/moved"
	src := apptest.OpenStore(t)
	if _, err := src.CreateRepo(ctx, core.NewRepo{URL: url, Name: "moved"}); err != nil {
		t.Fatal(err)
	}
	file, err := src.ExportWorkspace(ctx, core.DefaultWorkspace)
	if err != nil {
		t.Fatal(err)
	}
	var buf strings.Builder
	if err := core.WriteBoard(&buf, file); err != nil {
		t.Fatal(err)
	}
	st := apptest.OpenStore(t)
	by := store.AuditAs(ctx, core.Actor{Kind: "human", Name: "alice"})
	if _, err := st.ImportWorkspace(by, core.DefaultWorkspace, strings.NewReader(buf.String()), core.WorkspaceImport{}); err != nil {
		t.Fatal(err)
	}
	rd := apptest.NewReader()
	sess := mcpSession(t, mcpServerOn(t, st, WithReader(rd)).URL)

	if got := call[repoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA}); !got.Repo.NeedsRelink {
		t.Fatalf("imported repo_rules repo = %+v", got.Repo)
	}
	rd.SetFile(url, "version: 1\nverify:\n  - make test\n")
	if synced := call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA}); synced.Repo.NeedsRelink {
		t.Fatalf("repo_sync after a successful read = %+v", synced.Repo)
	}
	if got := call[repoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA}); got.Repo.NeedsRelink {
		t.Fatalf("repo_rules after a successful read = %+v", got.Repo)
	}
}
