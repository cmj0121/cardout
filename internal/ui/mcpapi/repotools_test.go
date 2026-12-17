package mcpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

func TestMCPRepoRegisterReadsRemote(t *testing.T) {
	rd := apptest.NewReader()
	const url = "https://github.com/cmj/cardout"
	rd.SetFile(url, "version: 1\nrepo:\n  hash: 1234ABCD\nverify:\n  - go test ./...\n")
	sess := uitest.MCPSession(t, uitest.MCPServerWith(t, rd).URL)

	repo := uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": "git@github.com:CMJ/cardout.git"})
	if repo.Hash != apptest.RepoA || repo.Name != "cmj/cardout" || repo.URL == nil || *repo.URL != url || repo.ReadStatus != "ok" ||
		repo.RulesHash == nil || *repo.RulesHash != "1234ABCD" || repo.LastReadAt == nil {
		t.Fatalf("repo_register = %+v", repo)
	}
	rd.SetErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	probes := len(rd.Probed())
	res := uitest.CallTool(t, sess, "repo_register", map[string]any{"agent": "a", "url": url + ".git"})
	if !res.IsError || uitest.ResultText(res) != "conflict: repository "+url+" already exists as "+apptest.RepoA {
		t.Fatalf("duplicate = %v %q", res.IsError, uitest.ResultText(res))
	}
	if n := len(rd.Probed()); n != probes {
		t.Errorf("duplicate probed %d times", n-probes)
	}
	rd.SetErr(url, nil)
	if res := uitest.CallTool(t, sess, "repo_register", map[string]any{"agent": "a", "hash": apptest.RepoB, "url": "https://github.com/x/y"}); !res.IsError {
		t.Fatal("repo_register accepted a hash")
	}

	rd.SetFile(url, "version: 1\nverify:\n  - make test\n")
	synced := uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "rules_yaml": "version: 1\nverify:\n  - ignored\n"})
	if synced.Source != "remote" || synced.RulesFile != "present" || !slices.Equal(synced.Rules.Verify, []string{"make test"}) ||
		synced.Repo.RulesHash != nil {
		t.Fatalf("repo_sync remote = %+v", synced)
	}
	if synced.Repo.LastCheckAt == nil || synced.Repo.NextCheckAt == nil || *synced.Repo.NextCheckAt <= *synced.Repo.LastCheckAt {
		t.Fatalf("repo_sync check times = %v, %v", synced.Repo.LastCheckAt, synced.Repo.NextCheckAt)
	}
	if got := uitest.Call[mcpapi.RepoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA}); got.Repo.NextCheckAt == nil ||
		*got.Repo.NextCheckAt != *synced.Repo.NextCheckAt {
		t.Fatalf("repo_rules check times = %v, want %v", got.Repo.NextCheckAt, *synced.Repo.NextCheckAt)
	}

	rd.SetErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	uitest.CallFail(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA}, "invalid")
	synced = uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "rules_yaml": "version: 1\nverify:\n  - from agent\n"})
	if synced.Source != "agent" || synced.RulesFile != "unknown" || !slices.Equal(synced.Rules.Verify, []string{"from agent"}) ||
		synced.Repo.ReadStatus != "unreadable" || synced.Repo.LastReadError == nil || !strings.Contains(*synced.Repo.LastReadError, "auth") {
		t.Fatalf("repo_sync agent = %+v", synced)
	}
	uitest.CallFail(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoC, "rules_yaml": "version: 1\n"}, "not_found")

	// repo_rules reads what the board stored: it neither reads the repository nor shows the token.
	rd.SetErr(url, nil)
	rd.SetFile(url, "version: 1\nrepo:\n  hash: 1234ABCD\n")
	res = uitest.CallTool(t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA})
	if res.IsError || strings.Contains(uitest.ResultText(res), `"token"`) {
		t.Fatalf("repo_rules = %v %q", res.IsError, uitest.ResultText(res))
	}
	got := uitest.Call[mcpapi.RepoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA})
	if !slices.Equal(got.Verify, []string{"from agent"}) || got.Repo.URL == nil || *got.Repo.URL != url ||
		got.Repo.ReadStatus != "unreadable" || got.Repo.RulesHash != nil || *got.Repo.LastReadAt != *synced.Repo.LastReadAt {
		t.Fatalf("repo_rules = %+v", got)
	}
	uitest.CallFail(t, sess, "repo_rules", map[string]any{"repo": apptest.RepoC}, "not_found")
}

func TestMCPRunReport(t *testing.T) {
	srv := uitest.MCPServer(t)
	sess := uitest.MCPSession(t, srv.URL)
	const agent = "claude-run"
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": agent, "url": "https://example.invalid/t/a"})
	c := uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": agent, "repo": apptest.RepoA, "type": "task", "subject": "s", "ac": []string{"ok"}})
	report := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent, "repo": apptest.RepoA, "reason": "backlog empty"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}

	r := uitest.Call[core.RunReport](t, sess, "run_report", report("run", "nightly", "text", "## Run\n\n- one card",
		"cards", []map[string]any{{"key": c.Key, "outcome": "blocked", "reason": "needs a human"}}))
	want := []core.RunCard{{Key: c.Key, Outcome: "blocked", Reason: "needs a human"}}
	if r.ID == 0 || r.Run != "nightly" || r.Agent != agent || r.Reason != "backlog empty" || r.Text != "## Run\n\n- one card" || !slices.Equal(r.Cards, want) {
		t.Fatalf("run_report = %+v", r)
	}
	if r := uitest.Call[core.RunReport](t, sess, "run_report", report()); r.Run != agent || len(r.Cards) != 0 {
		t.Fatalf("run_report without run or cards = %+v", r)
	}

	uitest.CallFail(t, sess, "run_report", report("repo", "0000000F"), "not_found")
	uitest.CallFail(t, sess, "run_report", report("text", strings.Repeat("x", core.MaxRunText+1)), "invalid")
	many := make([]map[string]any, core.MaxRunCards+1)
	for i := range many {
		many[i] = map[string]any{"key": c.Key, "outcome": "landed"}
	}
	uitest.CallFail(t, sess, "run_report", report("cards", many), "invalid")
	uitest.CallFail(t, sess, "run_report", report("reason", ""), "invalid")
	uitest.CallFail(t, sess, "run_report", report("agent", ""), "invalid")
	uitest.CallFail(t, sess, "run_report", report("cards", []map[string]any{{"key": "CO-" + apptest.RepoB + "-1", "outcome": "landed"}}), "invalid")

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

// TestMCPRepoSyncLocalRules: with no .cardout.yaml on the default branch, repo_sync says so and
// takes rules_yaml as the agent's rules; a pushed file takes over again.
func TestMCPRepoSyncLocalRules(t *testing.T) {
	rd := apptest.NewReader()
	const url = "https://github.com/cmj/cardout"
	sess := uitest.MCPSession(t, uitest.MCPServerWith(t, rd).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": url})

	synced := uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA})
	if synced.Source != "remote" || synced.RulesFile != "missing" || synced.Repo.ReadStatus != "ok" {
		t.Fatalf("repo_sync without a file = %+v", synced)
	}
	synced = uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "claude-x-1", "repo": apptest.RepoA,
		"rules_yaml": "version: 1\nverify:\n  - from local\n"})
	if synced.Source != "agent" || synced.RulesFile != "missing" || !slices.Equal(synced.Rules.Verify, []string{"from local"}) ||
		synced.Repo.ReadStatus != "ok" || synced.Repo.RulesSource == nil || *synced.Repo.RulesSource != "agent" ||
		synced.Repo.RulesSyncedBy == nil || *synced.Repo.RulesSyncedBy != "claude-x-1" || synced.Repo.RulesSyncedAt == nil {
		t.Fatalf("repo_sync with local rules = %+v", synced)
	}
	// A later sync without rules_yaml keeps them: the server's read finds no file.
	synced = uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA})
	if synced.Source != "agent" || synced.RulesFile != "missing" || !slices.Equal(synced.Rules.Verify, []string{"from local"}) {
		t.Fatalf("repo_sync after local rules = %+v", synced)
	}

	rd.SetFile(url, "version: 1\nverify:\n  - from remote\n")
	synced = uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA,
		"rules_yaml": "version: 1\nverify:\n  - from local\n"})
	if synced.Source != "remote" || synced.RulesFile != "present" || !slices.Equal(synced.Rules.Verify, []string{"from remote"}) {
		t.Fatalf("repo_sync with a pushed file = %+v", synced)
	}
	rd.DropFile(url)
	synced = uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA})
	if synced.Source != "remote" || synced.RulesFile != "missing" || len(synced.Rules.Verify) != 0 {
		t.Fatalf("repo_sync after the file was removed = %+v", synced)
	}
}

// TestMCPRepoSyncHomeDefaults: defaults_yaml lies under the repository's .cardout.yaml key by key,
// the response names each key's source, and a sync without it answers as before and clears them.
func TestMCPRepoSyncHomeDefaults(t *testing.T) {
	rd := apptest.NewReader()
	const url = "https://github.com/cmj/cardout"
	sess := uitest.MCPSession(t, uitest.MCPServerWith(t, rd).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": url})
	const home = "version: 1\nverify:\n  - make test\nagents:\n  parallel: 5\n  language: zh-TW\n  merge_method: squash\n"

	before := uitest.CallTool(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA})
	if strings.Contains(uitest.ResultText(before), `"sources"`) {
		t.Fatalf("repo_sync without defaults_yaml names sources: %s", uitest.ResultText(before))
	}

	// Home defaults only: the built-in defaults plus the home file.
	synced := uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "claude-x-1", "repo": apptest.RepoA, "defaults_yaml": home})
	if synced.Rules.Parallel != 5 || synced.Rules.Language != "zh-TW" || !slices.Equal(synced.Rules.Verify, []string{"make test"}) ||
		synced.Sources["agents.parallel"] != "home" || synced.Sources["git.trailer"] != "built-in" {
		t.Fatalf("repo_sync with home defaults = %+v", synced)
	}
	rules := uitest.Call[mcpapi.RepoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA})
	if rules.Parallel != 5 || rules.Sources["agents.language"] != "home" || rules.MergeMethod != "squash" ||
		rules.Sources["agents.merge_method"] != "home" {
		t.Fatalf("repo_rules under home defaults = %+v", rules)
	}

	// The local file sent as rules_yaml, with no file on the default branch, is the repo layer too.
	synced = uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "claude-x-1", "repo": apptest.RepoA, "defaults_yaml": home,
		"rules_yaml": "version: 1\nagents:\n  parallel: 1\n"})
	if synced.Source != "agent" || synced.Rules.Parallel != 1 || synced.Rules.Language != "zh-TW" || synced.Sources["agents.parallel"] != "repo" {
		t.Fatalf("repo_sync with local rules and home defaults = %+v", synced)
	}

	// Both: the repository file wins key by key, its list replaces the home one.
	rd.SetFile(url, "version: 1\nverify:\n  - go test ./...\nagents:\n  parallel: 2\n  merge_method: merge\n")
	synced = uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "claude-x-1", "repo": apptest.RepoA, "defaults_yaml": home})
	if synced.Rules.Parallel != 2 || synced.Rules.Language != "zh-TW" || !slices.Equal(synced.Rules.Verify, []string{"go test ./..."}) ||
		synced.Sources["agents.parallel"] != "repo" || synced.Sources["verify"] != "repo" || synced.Sources["agents.language"] != "home" ||
		synced.Rules.MergeMethod != "merge" || synced.Sources["agents.merge_method"] != "repo" {
		t.Fatalf("repo_sync with both = %+v", synced)
	}

	// inherit: false leaves the home defaults out.
	rd.SetFile(url, "version: 1\ninherit: false\nagents:\n  parallel: 2\n")
	synced = uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "claude-x-1", "repo": apptest.RepoA, "defaults_yaml": home})
	if synced.Rules.Parallel != 2 || synced.Rules.Language != "" || len(synced.Rules.Verify) != 0 || synced.Sources["agents.language"] != "built-in" {
		t.Fatalf("repo_sync with inherit: false = %+v", synced)
	}

	// Bad home defaults: invalid, naming the file and the key, and the rules stay.
	res := uitest.CallTool(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "defaults_yaml": "version: 1\nagents:\n  parallel: 99\n"})
	if !res.IsError || !strings.HasPrefix(uitest.ResultText(res), "invalid: defaults_yaml (the agent's ~/.cardout.yaml or ~/.cardout.yml): agents.parallel") {
		t.Fatalf("bad defaults: %q", uitest.ResultText(res))
	}

	// A bad merge_method is invalid and names the key.
	res = uitest.CallTool(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "defaults_yaml": "version: 1\nagents:\n  merge_method: ff\n"})
	if !res.IsError || !strings.HasPrefix(uitest.ResultText(res), "invalid: defaults_yaml (the agent's ~/.cardout.yaml or ~/.cardout.yml): agents.merge_method") {
		t.Fatalf("bad merge_method: %q", uitest.ResultText(res))
	}

	// A sync without defaults_yaml, as an older skill makes, answers exactly as before and clears them.
	rd.SetFile(url, "version: 1\nagents:\n  parallel: 2\n")
	uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "defaults_yaml": home})
	synced = uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA})
	if synced.Sources != nil || synced.Rules.Language != "" || synced.Rules.Parallel != 2 || len(synced.Rules.Verify) != 0 {
		t.Fatalf("repo_sync without defaults = %+v", synced)
	}
	if rules := uitest.Call[mcpapi.RepoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA}); rules.Sources != nil {
		t.Fatalf("repo_rules after clearing = %+v", rules)
	}
}

// TestMCPRepoSyncYAMLPanic: text the YAML library panics on is invalid, and the server lives on.
func TestMCPRepoSyncYAMLPanic(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServerWith(t, apptest.NewReader()).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": "https://github.com/cmj/cardout"})
	for _, key := range []string{"rules_yaml", "defaults_yaml"} {
		uitest.CallFail(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, key: "version: 1\nverify: !x\nhandle_time: 30m\n"}, "invalid")
	}
	uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA, "rules_yaml": "version: 1\n"})
}

// TestMCPRepoSyncStaleDefaults: a manager's sync replaces stored home defaults that no longer parse,
// or clears them when it sends none, wherever the repository's file comes from.
func TestMCPRepoSyncStaleDefaults(t *testing.T) {
	const url = "https://github.com/cmj/cardout"
	const home = "version: 1\nagents:\n  language: zh-TW\n"
	for name, args := range map[string]map[string]any{
		"read by the server": {"agent": "a", "repo": apptest.RepoA},
		"sent by the agent":  {"agent": "a", "repo": apptest.RepoA, "rules_yaml": "version: 1\nagents:\n  parallel: 2\n"},
	} {
		rd := apptest.NewReader()
		path := filepath.Join(t.TempDir(), "cardout.db")
		sess := uitest.MCPSession(t, uitest.MCPServerOn(t, apptest.OpenStoreAt(t, path), server.WithReader(rd)).URL)
		uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": url})
		if args["rules_yaml"] == nil {
			rd.SetFile(url, "version: 1\nagents:\n  parallel: 2\n")
		} else {
			rd.SetErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
		}
		apptest.ExecAt(t, path, "UPDATE repo_rules SET defaults = ?", staleDefaults)
		synced := uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", args)
		if synced.Rules.Parallel != 2 || synced.Rules.Language != "" || synced.Sources != nil {
			t.Errorf("%s: without defaults = %+v", name, synced)
		}

		apptest.ExecAt(t, path, "UPDATE repo_rules SET defaults = ?", staleDefaults)
		args["defaults_yaml"] = home
		synced = uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", args)
		if synced.Rules.Parallel != 2 || synced.Rules.Language != "zh-TW" || synced.Sources["agents.language"] != "home" {
			t.Errorf("%s: with fixed defaults = %+v", name, synced)
		}
	}
}

// TestMCPRepoSyncStaleDefaultsMember: a member cannot change stale home defaults, so their sync
// says who must do what, and leaves them stored.
func TestMCPRepoSyncStaleDefaultsMember(t *testing.T) {
	rd := apptest.NewReader()
	e := uitest.NewTok(t, server.WithReader(rd))
	rd.SetFile("https://example.invalid/o/one", "version: 1\n")
	_, member := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"m","access":"write","allRepos":true}`)
	sess := e.MCP(t, member)
	uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": e.R1})
	apptest.ExecAt(t, e.Path, "UPDATE repo_rules SET defaults = ?", staleDefaults)
	for range 2 {
		res := uitest.CallTool(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": e.R1})
		if text := uitest.ResultText(res); !res.IsError || !strings.HasPrefix(text, "invalid: the home defaults stored") ||
			!strings.Contains(text, "an owner or admin must run repo_sync") {
			t.Fatalf("member's sync = %q, want who must do what", text)
		}
	}
}

// staleDefaults are home defaults stored before a limit that now rejects them.
var staleDefaults = "version: 1\n" + strings.Repeat("\n", 150)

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
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st, server.WithReader(rd)).URL)

	if got := uitest.Call[mcpapi.RepoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA}); !got.Repo.NeedsRelink {
		t.Fatalf("imported repo_rules repo = %+v", got.Repo)
	}
	rd.SetFile(url, "version: 1\nverify:\n  - make test\n")
	if synced := uitest.Call[mcpapi.RepoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": apptest.RepoA}); synced.Repo.NeedsRelink {
		t.Fatalf("repo_sync after a successful read = %+v", synced.Repo)
	}
	if got := uitest.Call[mcpapi.RepoRulesOut](t, sess, "repo_rules", map[string]any{"repo": apptest.RepoA}); got.Repo.NeedsRelink {
		t.Fatalf("repo_rules after a successful read = %+v", got.Repo)
	}
}

// TestMCPRepoSyncClosed: repo_sync of a repository no admin approved answers not_approved before it
// looks at the rules sent, reads nothing and stores no rules.
func TestMCPRepoSyncClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cardout.db")
	st := apptest.OpenStoreAt(t, path)
	rd := &apptest.CountingReader{Reader: apptest.NewReader()}
	repo, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://github.com/cmj/cardout", Pending: true})
	if err != nil {
		t.Fatal(err)
	}
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st, server.WithReader(rd)).URL)
	for _, state := range []string{core.ReviewPending, core.ReviewRejected} {
		apptest.Review(t, path, repo.Hash, state)
		for name, args := range map[string]map[string]any{
			"plain":        {},
			"rules":        {"rules_yaml": "version: 1\nverify:\n  - sent\n"},
			"bad rules":    {"rules_yaml": "version: ["},
			"bad defaults": {"defaults_yaml": "version: ["},
		} {
			args["agent"], args["repo"] = "a", repo.Hash
			t.Run(state+" "+name, func(t *testing.T) { uitest.CallFail(t, sess, "repo_sync", args, "not_approved") })
		}
	}
	r, err := store.FindRepo(context.Background(), st, repo.Hash)
	if err != nil || r.ReadStatus != core.ReadUnknown || r.RulesSource != nil || rd.Reads.Load() != 0 {
		t.Fatalf("after the syncs = %+v, %v, with %d reads", r, err, rd.Reads.Load())
	}
}
