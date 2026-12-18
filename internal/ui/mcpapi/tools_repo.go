// The repository tools: repo_register, repo_sync, repo_rules and run_report, and the removed merge tools.

package mcpapi

import (
	"cmp"
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

type repoRegisterIn struct {
	Agent string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	URL   string `json:"url" jsonschema:"git URL of the repository (https://, ssh:// or git@host:owner/repo)"`
	Name  string `json:"name,omitempty" jsonschema:"repository display name; defaults to owner/repo"`
}

type repoSyncIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Repo      string `json:"repo" jsonschema:"repository hash"`
	RulesYAML string `json:"rules_yaml,omitempty" jsonschema:"full text of the repository's .cardout.yaml (at most 64 KiB); used only when the server cannot read the repository (then required) or the default branch has no .cardout.yaml (rulesFile missing)"`
	// DefaultsYAML is the agent's home ~/.cardout.yaml; leaving it out clears the defaults stored.
	DefaultsYAML string `json:"defaults_yaml,omitempty" jsonschema:"full text of the global defaults file in your home directory, ~/.cardout.yaml or ~/.cardout.yml (at most 64 KiB), laid under the repository's .cardout.yaml key by key; leave it out when there is none, which clears the defaults an earlier sync sent"`
}

// repoRulesOut is the rules in force, flattened, plus the repository as the board stored it.
type repoRulesOut struct {
	core.Rules
	Repo    core.Repo         `json:"repo"`
	Sources map[string]string `json:"sources,omitempty" jsonschema:"where each key in force comes from: built-in, home (the defaults_yaml an agent sent) or repo; present only while home defaults apply"`
}

type repoSyncOut struct {
	Repo   core.Repo  `json:"repo"`
	Rules  core.Rules `json:"rules"`
	Source string     `json:"source" jsonschema:"remote when the rules in force come from the default branch's .cardout.yaml (or the defaults), agent when they come from rules_yaml"`
	// RulesFile is RulesFilePresent or RulesFileMissing from the read just made, or rulesFileUnknown
	// when the server could not read the repository.
	RulesFile string `json:"rulesFile" jsonschema:"present or missing: whether the default branch has .cardout.yaml; unknown when the server cannot read the repository. With missing, send the local .cardout.yaml as rules_yaml"`
	// Sources is set only when the sync sent defaults_yaml, so a sync without it answers as before.
	Sources map[string]string `json:"sources,omitempty" jsonschema:"where each key in force comes from: built-in, home (defaults_yaml) or repo (.cardout.yaml); present only when defaults_yaml was sent"`
}

// rulesFileUnknown is repo_sync's rulesFile when the server could not read the repository.
const rulesFileUnknown = "unknown"

// rulesMissing reports whether the last read found no .cardout.yaml on repo's default branch.
func rulesMissing(repo core.Repo) bool {
	return core.Deref(repo.RulesFile) == core.RulesFileMissing
}

// rulesSource is where repo's rules in force came from; remote (the defaults) before any sync.
func rulesSource(repo core.Repo) string {
	return cmp.Or(core.Deref(repo.RulesSource), core.SourceRemote)
}

type runReportIn struct {
	Agent  string          `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the reporter"`
	Repo   string          `json:"repo" jsonschema:"repository hash"`
	Run    string          `json:"run,omitempty" jsonschema:"the run's name (at most 100 characters); defaults to agent"`
	Reason string          `json:"reason" jsonschema:"why the run ended (1..1000 characters), e.g. backlog empty or stopped by the user"`
	Text   string          `json:"text,omitempty" jsonschema:"the run's report in Markdown (at most 20000 characters)"`
	Cards  []runReportCard `json:"cards,omitempty" jsonschema:"each card the run worked, in report order (at most 200)"`
}

type runReportCard struct {
	Key     string `json:"key" jsonschema:"card key of the repository, e.g. CO-1A2B3C4D-7"`
	Outcome string `json:"outcome" jsonschema:"the card's outcome (1..40 characters), e.g. landed, passed, blocked, closed, skipped or failed"`
	Reason  string `json:"reason,omitempty" jsonschema:"one line on why (at most 1000 characters)"`
}

type repoIn struct {
	Repo string `json:"repo" jsonschema:"repository hash"`
}

// repoTools registers the tools that set a repository up and report on a run.
func (m *mcpTools) repoTools(s *mcp.Server) {
	st := m.st

	addTool(s, m, "repo_register", "Register a repository on the board by its git URL; the server generates its hash and reads its rules. An answer with review \"pending\" means the repository waits for a CardOut admin: nothing is read from it and no card is filed, queued or picked in it until it is approved.",
		func(ctx context.Context, in repoRegisterIn) (core.Repo, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return core.Repo{}, err
			}
			by.Member = store.TokenMember(ctx)
			login, pending := m.reviewed(ctx)
			if pending { // a request for review names a person, a session's too, never the agent
				by.Member = cmp.Or(by.Member, login, "unknown")
			}
			ctx, cancel := context.WithTimeout(store.AuditAs(ctx, by), mergecheck.Timeout)
			defer cancel()
			repo, err := st.CreateRepo(ctx, core.NewRepo{URL: in.URL, Name: in.Name, Pending: pending})
			if err != nil {
				return core.Repo{}, err
			}
			m.alerts.Send(adminalert.RepoAdded(by, repo))
			return m.mc.ReadNow(ctx, repo)
		})
	addTool(s, m, "repo_sync", "Refresh the board's rules for a repository: the server re-reads .cardout.yaml, or uses rules_yaml when it cannot read the repository or the default branch has no .cardout.yaml, and lays it over the home defaults sent as defaults_yaml; do this before working.",
		func(ctx context.Context, in repoSyncIn) (repoSyncOut, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return repoSyncOut{}, err
			}
			manager := setsRules(ctx)
			if !manager && (in.RulesYAML != "" || in.DefaultsYAML != "") {
				return repoSyncOut{}, errRulesByManager
			}
			repo, err := store.FindRepo(ctx, st, in.Repo)
			if err != nil {
				return repoSyncOut{}, err
			}
			if err := core.CheckReview(in.Repo, repo.Review); err != nil {
				return repoSyncOut{}, err
			}
			var defaults []byte
			if in.DefaultsYAML != "" {
				defaults = []byte(in.DefaultsYAML)
				if err := core.ParseDefaults(defaults); err != nil {
					return repoSyncOut{}, err
				}
			}
			ctx, cancel := context.WithTimeout(ctx, mergecheck.Timeout)
			defer cancel()
			out, err := m.syncRules(ctx, in, repo, manager, defaults, by)
			if err != nil {
				return repoSyncOut{}, err
			}
			if !manager {
				return out, nil // a member's sync keeps the home defaults an owner or admin sent
			}
			// The home defaults go on top of whichever repository file the sync just took.
			if _, out.Rules, err = st.SyncDefaults(ctx, in.Repo, defaults, by); err != nil {
				return repoSyncOut{}, err
			}
			if defaults != nil {
				out.Sources, _, err = st.RulesSources(ctx, in.Repo)
			}
			return out, err
		})
	addTool(s, m, "repo_rules", "Read the rules the board applies to a repository, and the repository as the board stored it (URL, read status, rulesHash); it does not read the repository.",
		func(ctx context.Context, in repoIn) (repoRulesOut, error) {
			repo, err := store.FindRepo(ctx, st, in.Repo)
			if err != nil {
				return repoRulesOut{}, err
			}
			rules, err := st.GetRules(ctx, in.Repo)
			if err != nil {
				return repoRulesOut{}, err
			}
			out := repoRulesOut{Rules: rules, Repo: repo}
			if sources, by, err := st.RulesSources(ctx, in.Repo); err != nil {
				return repoRulesOut{}, err
			} else if by != "" {
				out.Sources = sources
			}
			return out, nil
		})

	addTool(s, m, "run_report", "File a run's report on the board: why the run ended, a Markdown report and each card's outcome. Not a holder tool: it needs no pick token. The board keeps the newest 100 reports of a repository.",
		func(ctx context.Context, in runReportIn) (core.RunReport, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return core.RunReport{}, err
			}
			cards := make([]core.RunCard, len(in.Cards))
			for i, c := range in.Cards {
				cards[i] = core.RunCard(c)
			}
			return st.CreateRunReport(ctx, core.NewRunReport{Repo: in.Repo, Run: in.Run, Reason: in.Reason, Text: in.Text, Cards: cards}, by)
		})
}

// mergeStubs registers the removed merge tools, which only say where the merge check went.
func (m *mcpTools) mergeStubs(s *mcp.Server) {
	// TODO: remove the merge_due and merge_report stubs one release after the server-side merge check shipped.
	for _, name := range []string{"merge_due", "merge_report"} {
		addTool(s, m, name, "Removed: the merge check now runs on the server.",
			func(context.Context, map[string]any) (struct{}, error) { return struct{}{}, errMergeMoved })
	}
}

var errMergeMoved = reqctx.Invalid("the merge check now runs on the server; add this repository's URL on the board (Repo setup)")

// syncRules is repo_sync of repo before the home defaults: the server re-reads .cardout.yaml, or takes
// rules_yaml when it cannot read the repository or the default branch has none. No rules can be
// built over stored home defaults that no longer parse, so a manager's defaults (nil = none) replace
// those first.
func (m *mcpTools) syncRules(ctx context.Context, in repoSyncIn, repo core.Repo, manager bool, defaults []byte, by core.Actor) (repoSyncOut, error) {
	st := m.st
	if manager && core.CodeOf(st.CheckDefaults(ctx, in.Repo)) == core.Invalid {
		if _, _, err := st.SyncDefaults(ctx, in.Repo, defaults, by); err != nil {
			return repoSyncOut{}, err
		}
	}
	if repo.URL != nil {
		var read bool
		var err error
		if repo, read, err = m.mc.Refresh(ctx, in.Repo); err != nil {
			return repoSyncOut{}, err
		}
		if read && (in.RulesYAML == "" || !rulesMissing(repo)) {
			rules, err := st.GetRules(ctx, in.Repo)
			return repoSyncOut{Repo: repo, Rules: rules, Source: rulesSource(repo),
				RulesFile: cmp.Or(core.Deref(repo.RulesFile), rulesFileUnknown)}, err
		}
		if read {
			repo, rules, err := st.SyncRules(ctx, in.Repo, []byte(in.RulesYAML), core.SourceAgent, by)
			return repoSyncOut{Repo: repo, Rules: rules, Source: core.SourceAgent,
				RulesFile: core.RulesFileMissing}, err
		}
	}
	if in.RulesYAML == "" {
		if err := st.CheckDefaults(ctx, in.Repo); err != nil {
			return repoSyncOut{}, err // why the rules could not be read, and what to do
		}
		return repoSyncOut{}, reqctx.Invalid("rules_yaml is required: the server cannot read repository " + in.Repo)
	}
	repo, rules, err := st.SyncRules(ctx, in.Repo, []byte(in.RulesYAML), core.SourceAgent, by)
	return repoSyncOut{Repo: repo, Rules: rules, Source: core.SourceAgent, RulesFile: rulesFileUnknown}, err
}
