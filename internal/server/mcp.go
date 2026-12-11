package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/version"
	"github.com/cmj0121/cardout/skill"
)

// mcpMaxBody caps one MCP request body.
const mcpMaxBody = 1 << 20

// stopKey carries, in a request context, the context whose end starts server shutdown.
type stopKey struct{}

// stopDone is the Done channel of the shutdown context ctx carries, or nil without one.
func stopDone(ctx context.Context) <-chan struct{} {
	if s, ok := ctx.Value(stopKey{}).(context.Context); ok {
		return s.Done()
	}
	return nil
}

// liftDeadlines clears the server's read and write deadlines for a long-lived stream. A
// writer that cannot take deadlines answers ErrNotSupported and has none to lift.
func liftDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
}

// untilStop returns a child of ctx that is also cancelled when server shutdown starts.
func untilStop(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	if stop, ok := ctx.Value(stopKey{}).(context.Context); ok {
		unhook := context.AfterFunc(stop, cancel)
		return ctx, func() { unhook(); cancel() }
	}
	return ctx, cancel
}

type mcpTools struct {
	st      store.Store
	mc      *MergeChecker
	logger  zerolog.Logger
	drain   *Drain
	waiters *atomic.Int64 // card_wait calls in progress
	slots   waitSlots
}

// waitSlots counts the card_wait calls in progress of agent tokens, per workspace and per token.
type waitSlots struct {
	mu        sync.Mutex
	workspace map[int64]int64
	token     map[int64]int64
}

var errTooManyWaiters = &store.Error{Code: store.Busy, Message: "too many waiters"}

// holdWaiter takes a card_wait slot for ctx's caller, Busy when the server already holds
// maxWaiters or, for an agent token, its workspace or the token itself holds as many as it may;
// a call without one (local mode, the static bearer) counts only server-wide. release gives the
// slot back.
func (m *mcpTools) holdWaiter(ctx context.Context) (release func(), err error) {
	t := tokenOf(ctx)
	s := &m.slots
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.waiters.Load() >= maxWaiters || t != nil && (s.workspace[t.Workspace] >= maxWorkspaceWaiters || s.token[t.ID] >= maxTokenWaiters) {
		return nil, errTooManyWaiters
	}
	m.waiters.Add(1)
	if t != nil {
		if s.workspace == nil {
			s.workspace, s.token = map[int64]int64{}, map[int64]int64{}
		}
		s.workspace[t.Workspace]++
		s.token[t.ID]++
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		m.waiters.Add(-1)
		if t == nil {
			return
		}
		if s.workspace[t.Workspace]--; s.workspace[t.Workspace] == 0 {
			delete(s.workspace, t.Workspace)
		}
		if s.token[t.ID]--; s.token[t.ID] == 0 {
			delete(s.token, t.ID)
		}
	}, nil
}

// holderActor is the agent actor named name presenting token, the pick token its card_pick returned.
func holderActor(name, token string) (store.Actor, error) {
	by, err := agentActor(name)
	by.Token = token
	return by, err
}

// newMCP returns the Streamable HTTP handler exposing the agent tools over st. In service
// mode the SDK's loopback Host check is off: hostGuard checks Host, and a same-host proxy
// forwards the public one. card_wait returns at once once d drains, and counts itself in waiters.
func newMCP(st store.Store, mc *MergeChecker, logger zerolog.Logger, service bool, d *Drain, waiters *atomic.Int64) http.Handler {
	s := mcp.NewServer(&mcp.Implementation{Name: "cardout", Version: version.Version}, nil)
	m := &mcpTools{st: st, mc: mc, logger: logger, drain: d, waiters: waiters}
	m.register(s)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{
		SessionTimeout:             30 * time.Minute,
		MaxRequestBodyBytes:        mcpMaxBody,
		DisableLocalhostProtection: service,
		Logger:                     slog.New(zerolog.NewSlogHandler(logger)),
	})
	return stopStreams(h)
}

// stopStreams lifts the server's read and write deadlines from long-lived SSE GET
// streams and ends them when the server begins shutting down, so graceful shutdown
// is not held open by an idle agent.
func stopStreams(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		liftDeadlines(w)
		ctx, cancel := untilStop(r.Context())
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func addTool[In, Out any](s *mcp.Server, m *mcpTools, name, desc string, fn func(context.Context, In) (Out, error)) {
	addSchemaTool(s, m, &mcp.Tool{Name: name, Description: desc}, fn)
}

// addSchemaTool registers a tool whose schemas may be preset (for recursive types).
func addSchemaTool[In, Out any](s *mcp.Server, m *mcpTools, t *mcp.Tool, fn func(context.Context, In) (Out, error)) {
	mcp.AddTool(s, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		ctx, err := m.scope(ctx, req, t.Name, in)
		var out Out
		if err == nil {
			out, err = fn(ctx, in)
		}
		if err != nil {
			var zero Out
			return nil, zero, m.toolError(ctx, t.Name, err)
		}
		return nil, out, nil
	})
}

// recursiveSchema infers the schema of T, where every []R refers to the $defs entry name for R.
func recursiveSchema[T, R any](name string) *jsonschema.Schema {
	opts := &jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[[]R](): {Type: "array", Items: &jsonschema.Schema{Ref: "#/$defs/" + name}},
	}}
	def, err := jsonschema.For[R](opts)
	if err != nil {
		panic(err)
	}
	s, err := jsonschema.For[T](opts)
	if err != nil {
		panic(err)
	}
	s.Defs = map[string]*jsonschema.Schema{name: def}
	return s
}

// toolError renders a store error as "<code>: <message>"; anything else is hidden.
func (m *mcpTools) toolError(ctx context.Context, name string, err error) error {
	if e, ok := errors.AsType[*store.Error](err); ok {
		return fmt.Errorf("%s: %s", e.Code, e.Message)
	}
	reqLog(ctx, &m.logger).Error().Err(err).Str("tool", name).Msg("tool failed")
	return errors.New("internal: internal error")
}

func agentActor(name string) (store.Actor, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > store.MaxAgentName {
		return store.Actor{}, invalid(fmt.Sprintf("agent must be 1..%d characters", store.MaxAgentName))
	}
	return store.Actor{Kind: "agent", Name: name}, nil
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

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
	store.Rules
	Repo    store.Repo        `json:"repo"`
	Sources map[string]string `json:"sources,omitempty" jsonschema:"where each key in force comes from: built-in, home (the defaults_yaml an agent sent) or repo; present only while home defaults apply"`
}

type repoSyncOut struct {
	Repo   store.Repo  `json:"repo"`
	Rules  store.Rules `json:"rules"`
	Source string      `json:"source" jsonschema:"remote when the rules in force come from the default branch's .cardout.yaml (or the defaults), agent when they come from rules_yaml"`
	// RulesFile is RulesFilePresent or RulesFileMissing from the read just made, or rulesFileUnknown
	// when the server could not read the repository.
	RulesFile string `json:"rulesFile" jsonschema:"present or missing: whether the default branch has .cardout.yaml; unknown when the server cannot read the repository. With missing, send the local .cardout.yaml as rules_yaml"`
	// Sources is set only when the sync sent defaults_yaml, so a sync without it answers as before.
	Sources map[string]string `json:"sources,omitempty" jsonschema:"where each key in force comes from: built-in, home (defaults_yaml) or repo (.cardout.yaml); present only when defaults_yaml was sent"`
}

// rulesFileUnknown is repo_sync's rulesFile when the server could not read the repository.
const rulesFileUnknown = "unknown"

// deref returns *p, or "" for nil.
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// rulesMissing reports whether the last read found no .cardout.yaml on repo's default branch.
func rulesMissing(repo store.Repo) bool {
	return deref(repo.RulesFile) == store.RulesFileMissing
}

// rulesSource is where repo's rules in force came from; remote (the defaults) before any sync.
func rulesSource(repo store.Repo) string {
	return cmp.Or(deref(repo.RulesSource), store.SourceRemote)
}

type skillIn struct {
	Agent string `json:"agent,omitempty" jsonschema:"the agent whose skill to read, such as claude, agent (the agent-neutral AGENTS.md template), codex (Codex CLI) or grok (Grok Build); empty is claude, the skill at /skill/cardout/; an unknown agent is invalid"`
}

// skillAgent returns the agent named name (empty is the default), or invalid naming every agent the server serves.
func skillAgent(name string) (*skill.Agent, error) {
	a, ok := skill.Lookup(name)
	if !ok {
		return nil, invalid("agent must be one of: " + strings.Join(skill.AgentNames(), ", "))
	}
	return a, nil
}

type skillVersionOut struct {
	Version string `json:"version" jsonschema:"version of the skill this server serves at /skill/; compare it with the installed skill's VERSION file"`
}

type skillInstallOut struct {
	Version string   `json:"version" jsonschema:"version of the skill the command installs; the same as skill_version"`
	Files   []string `json:"files" jsonschema:"every file the command writes, relative to the skill's directory, VERSION last"`
	Command string   `json:"command" jsonschema:"one sh script; run it from the skill's directory (cd <dir> && <command>) to write every skill file and VERSION; it carries no credential"`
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

type cardListIn struct {
	Repo   string   `json:"repo,omitempty" jsonschema:"repository hash; the same as repos with one hash"`
	Repos  []string `json:"repos,omitempty" jsonschema:"repository hashes (at most 100), with repo if set; with neither, every repository you can access"`
	Status []string `json:"status,omitempty" jsonschema:"keep only these statuses"`
	Type   []string `json:"type,omitempty" jsonschema:"keep only these card types"`
	Parent string   `json:"parent,omitempty" jsonschema:"keep only direct children of this card key"`
	Q      string   `json:"q,omitempty" jsonschema:"Case-insensitive text to find in the subject or summary"`
}

// listedCard is a card without its activity log.
type listedCard struct {
	store.Card
	Activity []store.Event `json:"activity,omitempty"`
}

type cardListOut struct {
	Cards []listedCard `json:"cards"`
}

type keyIn struct {
	Key  string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
}

type agentKeyIn struct {
	Agent string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key   string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo  string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
}

// pickIn names the card to pick and the model the picking agent runs on.
type pickIn struct {
	agentKeyIn
	Model *string `json:"model,omitempty" jsonschema:"the model you run on, recorded with the pick; optional"`
}

// holderKeyIn names a card a holder tool acts on, with the token of its pick.
type holderKeyIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
}

// holderTextIn is holderKeyIn with a comment.
type holderTextIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	Text      string `json:"text" jsonschema:"comment recorded on the card"`
}

// cardBlockIn is holderTextIn with an optional block cause.
type cardBlockIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	Text      string `json:"text" jsonschema:"comment recorded on the card"`
	Cause     string `json:"cause,omitempty" jsonschema:"why the card is blocked, one of: question (a question for a human), proposal (work proposed for a human to settle), gaps (a goal verification found unmet criteria), agent_failed (you could not finish the work), rules_change (the work changes .cardout.yaml and waits on a human to review and merge its pull request; the merge check marks the card merged once it lands); empty records unknown, any other value is invalid"`
}

type cardReleaseIn struct {
	Agent string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key   string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo  string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	Text  string `json:"text,omitempty" jsonschema:"optional comment recorded on the card"`
}

// holderReleaseIn is holderKeyIn with an optional comment.
type holderReleaseIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	Text      string `json:"text,omitempty" jsonschema:"optional comment recorded on the card"`
}

type cardStatusIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	To        string `json:"to" jsonschema:"next status: planning (from queued), processing or verifying"`
	Text      string `json:"text" jsonschema:"comment explaining the move"`
	// ChangesRequested hands a verifying card back after its pull request got "Request changes".
	ChangesRequested bool `json:"changes_requested,omitempty" jsonschema:"true when a verifying card goes back to processing because its pull request got Request changes; counts a review round and blocks the card at blocked.max_review_rounds"`
}

// pickOut is the picked card with the token every holder tool on it must present; it is
// returned only here, once per pick.
type pickOut struct {
	store.Card
	PickToken string `json:"pick_token,omitempty" jsonschema:"present on every holder tool for this card while you hold it; absent when the pick came back blocked"`
}

type cardsOut struct {
	Cards []store.Card `json:"cards"`
}

// waitPoll is how often card_wait re-reads the store.
var waitPoll = 2 * time.Second

// maxWaiters caps the card_wait calls in progress server-wide; of agent tokens, maxWorkspaceWaiters
// caps those of one workspace and maxTokenWaiters those of one token, so no one token or workspace
// takes every slot. More are Busy.
var (
	maxWaiters          int64 = 16
	maxWorkspaceWaiters int64 = 8
	maxTokenWaiters     int64 = 4
)

const (
	maxWaitExclude = 500
	maxWaitSeconds = 120
	maxRepos       = 100
)

type cardWaitIn struct {
	Repo           string   `json:"repo,omitempty" jsonschema:"repository hash; the same as repos with one hash"`
	Repos          []string `json:"repos,omitempty" jsonschema:"repository hashes (at most 100), with repo if set; with neither, every repository you can access"`
	Exclude        []string `json:"exclude,omitempty" jsonschema:"card keys to ignore (at most 500)"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty" jsonschema:"how long to wait, 1..120 seconds; default 60"`
	QueuedBy       string   `json:"queued_by,omitempty" jsonschema:"human (default): only cards last queued by a person; any: also cards an agent queued"`
	Agent          string   `json:"agent,omitempty" jsonschema:"your agent name; when set, only cards with no agent or whose agent your name starts with"`
	Model          string   `json:"model,omitempty" jsonschema:"the model you run on; when set, only cards with no model or whose model it matches, as card_pick checks it"`
	Goals          bool     `json:"goals,omitempty" jsonschema:"true: also unpicked verifying epics and stories, whose own acceptance criteria wait for a goal verification; queued_by then looks at the tasks and bugs beneath each"`
	Plan           bool     `json:"plan,omitempty" jsonschema:"true: also unpicked empty epics and stories, with no cards beneath them, queued or planning to be planned into tasks; queued_by looks at each one's own queue event, as for a task"`
}

type cardLinkIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	Branch    string `json:"branch,omitempty" jsonschema:"git branch the work is on; empty leaves it unchanged"`
	PR        string `json:"pr,omitempty" jsonschema:"pull request URL (http or https); empty leaves it unchanged"`
	// StackedOn is a pointer so an empty string (clear) differs from leaving it out (unchanged).
	StackedOn *string `json:"stacked_on,omitempty" jsonschema:"key of the card whose branch this card's branch is stacked on; an empty string clears it, leaving it out keeps it"`
	// DependsOn is a pointer so an empty list (clear) differs from leaving it out (unchanged).
	DependsOn *[]string `json:"depends_on,omitempty" jsonschema:"keys of the cards this card waits on before it is dispatched; replaces the list, an empty list clears it, leaving it out keeps it"`
}

type cardFileIn struct {
	Agent     string   `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Repo      string   `json:"repo" jsonschema:"repository hash"`
	Type      string   `json:"type" jsonschema:"epic, story, task or bug"`
	Subject   string   `json:"subject" jsonschema:"one-line title"`
	Summary   string   `json:"summary,omitempty" jsonschema:"longer description"`
	AC        []string `json:"ac,omitempty" jsonschema:"acceptance criteria, one per item"`
	Parent    string   `json:"parent,omitempty" jsonschema:"parent card key"`
	ForAgent  string   `json:"for_agent,omitempty" jsonschema:"agent name prefix that may pick the card (e.g. claude, codex); empty = any agent"`
	Model     string   `json:"model,omitempty" jsonschema:"model the sub-agent working the card should use (e.g. opus, sonnet or a full model ID); empty = no preference"`
	DependsOn []string `json:"depends_on,omitempty" jsonschema:"keys of existing tasks or bugs this task or bug waits on: it is not dispatched until each has passed or merged"`
	Routine   bool     `json:"routine,omitempty" jsonschema:"true: a routine task that starts over from initial each time a round of it ends; a task only, and no card may depend on or stack on it"`
}

// cardConvertIn asks card_convert for a card's new type, as POST /cards/:key/convert does.
type cardConvertIn struct {
	Agent  string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key    string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo   string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	Type   string `json:"type" jsonschema:"the card's new type: epic, story, task or bug"`
	Mode   string `json:"mode,omitempty" jsonschema:"how the cards beneath it are reshaped when the type changes level: demote or detach going down; wrap, promote or detach going up; empty when it has none beneath it or for task <-> bug"`
	DryRun bool   `json:"dry_run,omitempty" jsonschema:"true: report the changes the conversion would make and write none"`
}

type treeIn struct {
	Type      string   `json:"type" jsonschema:"epic, story, task or bug"`
	Subject   string   `json:"subject" jsonschema:"one-line title"`
	Summary   string   `json:"summary,omitempty" jsonschema:"longer description"`
	AC        []string `json:"ac,omitempty" jsonschema:"acceptance criteria, one per item"`
	ForAgent  string   `json:"for_agent,omitempty" jsonschema:"agent name prefix that may pick the card (e.g. claude, codex); empty = any agent"`
	Model     string   `json:"model,omitempty" jsonschema:"model the sub-agent working the card should use (e.g. opus, sonnet or a full model ID); empty = no preference"`
	DependsOn []string `json:"depends_on,omitempty" jsonschema:"keys of existing tasks or bugs, or the ref of a card filed earlier in this same call, this task or bug waits on: it is not dispatched until each has passed or merged"`
	Routine   bool     `json:"routine,omitempty" jsonschema:"true: a routine task that starts over from initial each time a round of it ends; a task only, and no card may depend on or stack on it"`
	Ref       string   `json:"ref,omitempty" jsonschema:"batch-local label other cards of this same call name in depends_on; not stored"`
	Children  []treeIn `json:"children,omitempty" jsonschema:"child cards, filed in order"`
}

func (t treeIn) store() store.NewTree {
	n := store.NewTree{Type: t.Type, Subject: t.Subject, Summary: t.Summary, AC: t.AC, Agent: optional(t.ForAgent), Model: optional(t.Model), DependsOn: t.DependsOn, Routine: t.Routine, Ref: t.Ref}
	for _, c := range t.Children {
		n.Children = append(n.Children, c.store())
	}
	return n
}

type cardFileTreeIn struct {
	Agent  string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Repo   string `json:"repo" jsonschema:"repository hash"`
	Parent string `json:"parent,omitempty" jsonschema:"card key the root is filed under"`
	Root   treeIn `json:"root" jsonschema:"the card tree to file"`
}

// holderTool registers a tool that takes agent, key, pick_token and text and calls a holder method.
func holderTool(s *mcp.Server, m *mcpTools, name, desc string, fn func(context.Context, string, string, store.Actor) (store.Card, error)) {
	addTool(s, m, name, desc, func(ctx context.Context, in holderTextIn) (store.Card, error) {
		by, err := holderActor(in.Agent, in.PickToken)
		if err != nil {
			return store.Card{}, err
		}
		key, err := m.st.ResolveKey(ctx, in.Key, in.Repo)
		if err != nil {
			return store.Card{}, err
		}
		return fn(ctx, key, in.Text, by)
	})
}

func (m *mcpTools) register(s *mcp.Server) {
	st := m.st

	addTool(s, m, "repo_register", "Register a repository on the board by its git URL; the server generates its hash and reads its rules.",
		func(ctx context.Context, in repoRegisterIn) (store.Repo, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return store.Repo{}, err
			}
			ctx, cancel := context.WithTimeout(store.AuditAs(ctx, by), checkTimeout)
			defer cancel()
			repo, err := st.CreateRepo(ctx, store.NewRepo{URL: in.URL, Name: in.Name})
			if err != nil {
				return store.Repo{}, err
			}
			repo, _, err = m.mc.refresh(ctx, repo.Hash)
			return repo, err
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
			var defaults []byte
			if in.DefaultsYAML != "" {
				defaults = []byte(in.DefaultsYAML)
				if err := store.ParseDefaults(defaults); err != nil {
					return repoSyncOut{}, err
				}
			}
			ctx, cancel := context.WithTimeout(ctx, checkTimeout)
			defer cancel()
			out, err := m.syncRules(ctx, in, by)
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
			repo, err := findRepo(ctx, st, in.Repo)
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
		func(ctx context.Context, in runReportIn) (store.RunReport, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return store.RunReport{}, err
			}
			cards := make([]store.RunCard, len(in.Cards))
			for i, c := range in.Cards {
				cards[i] = store.RunCard(c)
			}
			return st.CreateRunReport(ctx, store.NewRunReport{Repo: in.Repo, Run: in.Run, Reason: in.Reason, Text: in.Text, Cards: cards}, by)
		})

	addTool(s, m, "skill_version", "Read the version of the CardOut skill this server serves for an agent (default claude); an installed skill whose VERSION differs is out of date.",
		func(_ context.Context, in skillIn) (skillVersionOut, error) {
			a, err := skillAgent(in.Agent)
			if err != nil {
				return skillVersionOut{}, err
			}
			return skillVersionOut{Version: a.Version()}, nil
		})
	addTool(s, m, "skill_install", "Read the command that installs or updates the CardOut skill this server serves for an agent (default claude): one sh script, run from the skill's directory, that writes every skill file and VERSION; it needs no token.",
		func(_ context.Context, in skillIn) (skillInstallOut, error) {
			a, err := skillAgent(in.Agent)
			if err != nil {
				return skillInstallOut{}, err
			}
			return skillInstallOut{Version: a.Version(), Files: a.InstallFiles(), Command: a.InstallCommand()}, nil
		})

	addTool(s, m, "card_list", "List the cards of one or more repositories, each repository's in rank order; filter by status, type, parent or text.",
		func(ctx context.Context, in cardListIn) (cardListOut, error) {
			repos, access, err := m.repos(ctx, in.Repo, in.Repos)
			if err != nil {
				return cardListOut{}, err
			}
			out := cardListOut{Cards: []listedCard{}}
			for _, repo := range repos {
				cards, err := st.ListCards(ctx, store.CardFilter{Repo: repo, Status: in.Status, Type: in.Type, Query: in.Q})
				if err != nil {
					return cardListOut{}, err
				}
				if !access[repo] {
					return cardListOut{}, repoNotFound(repo)
				}
				for _, c := range cards {
					if in.Parent != "" && (c.Parent == nil || *c.Parent != in.Parent) {
						continue
					}
					out.Cards = append(out.Cards, listedCard{Card: c})
				}
			}
			return out, nil
		})
	addTool(s, m, "card_get", "Read one card with its activity log.",
		func(ctx context.Context, in keyIn) (store.Card, error) {
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return store.Card{}, err
			}
			return st.GetCard(ctx, key)
		})
	nodeSchema := recursiveSchema[store.Node, store.Node]("node")
	addSchemaTool(s, m, &mcp.Tool{Name: "card_tree", Description: "Read a card and all of its descendants.", OutputSchema: nodeSchema},
		func(ctx context.Context, in keyIn) (store.Node, error) {
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return store.Node{}, err
			}
			return st.Tree(ctx, key)
		})

	addTool(s, m, "card_file", "File one new card at the bottom of the repository's backlog.",
		func(ctx context.Context, in cardFileIn) (store.Card, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return store.Card{}, err
			}
			return st.CreateCard(ctx, store.NewCard{
				Repo: in.Repo, Type: in.Type, Subject: in.Subject, Summary: in.Summary,
				AC: in.AC, Parent: optional(in.Parent), Agent: optional(in.ForAgent), Model: optional(in.Model), DependsOn: in.DependsOn, Routine: in.Routine, Place: "bottom",
			}, by)
		})
	addSchemaTool(s, m, &mcp.Tool{
		Name:         "card_file_tree",
		Description:  "File a whole card tree (e.g. an epic with stories and tasks) in one step.",
		InputSchema:  recursiveSchema[cardFileTreeIn, treeIn]("tree"),
		OutputSchema: nodeSchema,
	},
		func(ctx context.Context, in cardFileTreeIn) (store.Node, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return store.Node{}, err
			}
			return st.CreateTree(ctx, in.Repo, optional(in.Parent), in.Root.store(), by)
		})

	addTool(s, m, "card_convert", "Change a card's type and reshape the cards beneath it as mode says, in one step; returns every card it changes. Not a holder tool: no card in the subtree may be picked, processing, verifying or merged. Use dry_run first to preview, and convert only when a person asked to.",
		func(ctx context.Context, in cardConvertIn) (store.Conversion, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return store.Conversion{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return store.Conversion{}, err
			}
			return st.ConvertCard(ctx, key, store.Convert{Type: in.Type, Mode: in.Mode, DryRun: in.DryRun}, by)
		})

	addTool(s, m, "card_pick", "Pick a task or bug to work on, or a verifying epic or story to verify its goal; check the returned status, it may come back blocked. Keep the returned pick_token: every holder tool on the card needs it.",
		func(ctx context.Context, in pickIn) (pickOut, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return pickOut{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return pickOut{}, err
			}
			c, err := st.PickCard(ctx, key, in.Model, by)
			return pickOut{Card: c, PickToken: c.PickToken}, err
		})
	queueTool := func(name, desc string, fn func(context.Context, string, string, store.Actor) ([]store.Card, error)) {
		addTool(s, m, name, desc, func(ctx context.Context, in cardReleaseIn) (cardsOut, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return cardsOut{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return cardsOut{}, err
			}
			cards, err := fn(ctx, key, in.Text, by)
			return cardsOut{Cards: cards}, err
		})
	}
	queueTool("card_queue", "Queue a task or bug (or every initial task/bug under an epic or story) so agents can pick it.", st.QueueCard)
	queueTool("card_unqueue", "Take queued cards back to initial.", st.UnqueueCard)
	addTool(s, m, "card_wait", "Wait until one of the repositories has an unpicked queued, planning, processing or verifying task or bug not in exclude and not waiting on its depends_on (by default only ones a person queued; with agent, only ones that agent may pick; with model, only ones an agent on that model may pick; with goals, also verifying epics and stories waiting for a goal verification; with plan, also queued or planning empty epics and stories, with no cards beneath them, waiting to be planned); returns them in rank order within each repository, interleaved across repositories by when each was last queued, or none on timeout or server drain.",
		m.wait)
	addTool(s, m, "card_release", "Holder only. Give a card back without changing its status.",
		func(ctx context.Context, in holderReleaseIn) (store.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return store.Card{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return store.Card{}, err
			}
			return st.ReleaseCard(ctx, key, in.Text, by)
		})
	addTool(s, m, "card_renew", "Holder only. Extend your lease on a card you are still working on.",
		func(ctx context.Context, in holderKeyIn) (store.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return store.Card{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return store.Card{}, err
			}
			return st.RenewCard(ctx, key, by)
		})
	addTool(s, m, "card_status", "Holder only. Move a card you hold to its next status, with a comment.",
		func(ctx context.Context, in cardStatusIn) (store.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return store.Card{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return store.Card{}, err
			}
			if in.ChangesRequested {
				if in.To != "processing" {
					return store.Card{}, invalid("changes_requested moves a verifying card to processing only")
				}
				return st.RequestChanges(ctx, key, in.Text, by)
			}
			c, err := st.SetStatus(ctx, key, in.To, in.Text, by)
			if err != nil {
				return c, err
			}
			return m.mc.recordBase(ctx, c), nil
		})
	addTool(s, m, "card_link", "Holder only. Record the branch, pull request URL, stacked-on base card and/or the cards it depends on of a card you hold.",
		func(ctx context.Context, in cardLinkIn) (store.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return store.Card{}, err
			}
			branch, pr := optional(in.Branch), optional(in.PR)
			if branch == nil && pr == nil && in.StackedOn == nil && in.DependsOn == nil {
				return store.Card{}, invalid("branch, pr, stacked_on or depends_on is required")
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return store.Card{}, err
			}
			var c store.Card
			if in.DependsOn != nil {
				if c, err = st.DependCard(ctx, key, *in.DependsOn, by); err != nil {
					return c, err
				}
			}
			if in.StackedOn != nil {
				if c, err = st.StackCard(ctx, key, in.StackedOn, by); err != nil {
					return c, err
				}
			}
			if branch != nil || pr != nil {
				return st.LinkCard(ctx, key, branch, pr, by)
			}
			return c, nil
		})
	holderTool(s, m, "card_comment", "Holder only. Add a comment to a card you hold.", st.Comment)
	holderTool(s, m, "card_fail", "Holder only. Record a failed verification and send the card back to processing.", st.FailVerify)
	holderTool(s, m, "card_pass", "Holder only. Record a passed verification; a task or bug then waits for its merge check, an epic or story is merged.", st.PassCard)
	addTool(s, m, "card_block", "Holder only. Block a card you cannot finish, saying why, and drop it; a failed goal verification blocks its epic or story with the gaps. Optional cause: question, proposal, gaps, agent_failed or rules_change; empty records unknown.",
		func(ctx context.Context, in cardBlockIn) (store.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return store.Card{}, err
			}
			key, err := m.st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return store.Card{}, err
			}
			return st.BlockCard(ctx, key, in.Text, in.Cause, by)
		})
	holderTool(s, m, "card_close", "Holder only. Close a card that will not be done, saying why.",
		func(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
			closed, err := m.mc.closeCard(ctx, key, text, by)
			return closed.Card, err
		})

	// TODO: remove the merge_due and merge_report stubs one release after the server-side merge check shipped.
	for _, name := range []string{"merge_due", "merge_report"} {
		addTool(s, m, name, "Removed: the merge check now runs on the server.",
			func(context.Context, map[string]any) (struct{}, error) { return struct{}{}, errMergeMoved })
	}
}

// wait polls the store every waitPoll for ready cards until there is one, the timeout,
// the drain or server stop (both answer no cards), or ctx ends.
func (m *mcpTools) wait(ctx context.Context, in cardWaitIn) (cardListOut, error) {
	timeout := in.TimeoutSeconds
	if timeout == 0 {
		timeout = 60
	}
	if timeout < 1 || timeout > maxWaitSeconds {
		return cardListOut{}, invalid(fmt.Sprintf("timeout_seconds must be 1..%d", maxWaitSeconds))
	}
	if len(in.Exclude) > maxWaitExclude {
		return cardListOut{}, invalid(fmt.Sprintf("exclude may hold at most %d keys", maxWaitExclude))
	}
	anyQueuer := in.QueuedBy == "any"
	if in.QueuedBy != "" && in.QueuedBy != "human" && !anyQueuer {
		return cardListOut{}, invalid("queued_by must be human or any")
	}
	if in.Agent != "" {
		if _, err := agentActor(in.Agent); err != nil {
			return cardListOut{}, err
		}
	}
	model, err := store.CheckModel(in.Model)
	if err != nil {
		return cardListOut{}, err
	}
	repos, access, err := m.repos(ctx, in.Repo, in.Repos)
	if err != nil {
		return cardListOut{}, err
	}
	for _, repo := range repos {
		if !access[repo] {
			return cardListOut{}, repoNotFound(repo)
		}
	}
	release, err := m.holdWaiter(ctx)
	if err != nil {
		return cardListOut{}, err
	}
	defer release()
	none := cardListOut{Cards: []listedCard{}}
	if m.drain.Draining() {
		return none, nil
	}
	stop := stopDone(ctx)
	excluded := make(map[string]bool, len(in.Exclude))
	for _, k := range in.Exclude {
		excluded[k] = true
	}
	deadline := time.NewTimer(time.Duration(timeout) * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(waitPoll)
	defer tick.Stop()
	every := in.Repo == "" && len(in.Repos) == 0
	for {
		if every {
			// with none named, follow the repositories registered or deleted while waiting
			if repos, _, err = m.repos(ctx, "", nil); err != nil {
				return cardListOut{}, err
			}
		}
		out, err := m.ready(ctx, repos, excluded, anyQueuer, in.Agent, model, in.Goals, in.Plan)
		if err != nil || len(out.Cards) > 0 {
			return out, err
		}
		select {
		case <-ctx.Done():
			return cardListOut{}, ctx.Err()
		case <-m.drain.Done():
			return none, nil
		case <-stop:
			return none, nil
		case <-deadline.C:
			return none, nil
		case <-tick.C:
		}
	}
}

// accessibleRepos lists the repositories the caller may read, in ListRepos order: today every
// repository of its workspace. Per-repository grants narrow the list here.
func (m *mcpTools) accessibleRepos(ctx context.Context) ([]store.Repo, error) {
	return m.st.ListRepos(ctx)
}

// repos returns the hashes repo and repos name, repo first and without repeats, or every
// accessible repository when both are empty, with the set of hashes the caller may read.
func (m *mcpTools) repos(ctx context.Context, repo string, repos []string) ([]string, map[string]bool, error) {
	if len(repos) > maxRepos {
		return nil, nil, invalid(fmt.Sprintf("repos may hold at most %d hashes", maxRepos))
	}
	accessible, err := m.accessibleRepos(ctx)
	if err != nil {
		return nil, nil, err
	}
	access := make(map[string]bool, len(accessible))
	all := make([]string, 0, len(accessible))
	for _, r := range accessible {
		access[r.Hash] = true
		all = append(all, r.Hash)
	}
	named := repos
	if repo != "" {
		named = append([]string{repo}, repos...)
	}
	if len(named) == 0 {
		return all, access, nil
	}
	out := make([]string, 0, len(named))
	for _, h := range named {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out, access, nil
}

func repoNotFound(hash string) error {
	return &store.Error{Code: store.NotFound, Message: "repository " + hash + " not found"}
}

// readyCard is a card card_wait may return, with when it was last queued.
type readyCard struct {
	listedCard
	queuedAt string
}

// ready lists the unpicked pickable tasks and bugs of repos not in excluded and not waiting on
// a dependency, each repository's in rank order, interleaved by when each was last queued; unless
// anyQueuer, only those whose latest queue event is not by an agent; with agent, only those it may pick;
// with model, only those an agent on that model may pick.
// With goals it also lists the unpicked verifying epics and stories, each queued as the latest
// queue event of the tasks and bugs beneath it. With plan it also lists the unpicked empty epics
// and stories in queued or planning, not waiting on a dependency, each queued as its own latest
// queue event.
func (m *mcpTools) ready(ctx context.Context, repos []string, excluded map[string]bool, anyQueuer bool, agent, model string, goals, plan bool) (cardListOut, error) {
	queues := make([][]readyCard, 0, len(repos))
	for _, repo := range repos {
		f := store.CardFilter{Repo: repo, Status: store.Pickable, Type: []string{"task", "bug"}}
		switch {
		case goals:
			f = store.CardFilter{Repo: repo}
		case plan:
			f.Type = append(f.Type, "epic", "story")
		}
		cards, err := m.st.ListCards(ctx, f)
		if err != nil {
			return cardListOut{}, err
		}
		var queue []readyCard
		for _, c := range cards {
			if c.Pick != nil || excluded[c.Key] || agent != "" && !store.AgentMatches(c.Agent, agent) ||
				model != "" && !store.ModelMatches(c.Model, model) {
				continue
			}
			var queued store.Event
			var ok bool
			switch {
			case plan && (c.Type == "epic" || c.Type == "story") && !c.Derived && (c.Status == "queued" || c.Status == "planning"):
				if len(c.WaitingOn) > 0 {
					continue
				}
				queued, ok = lastQueue(c.Activity)
			case c.Type == "epic" || c.Type == "story":
				if !goals || c.Status != "verifying" {
					continue
				}
				queued, ok = lastQueueBeneath(cards, c.Key)
				if anyQueuer && !ok {
					queued, ok = store.Event{At: c.UpdatedAt}, true
				}
			case !slices.Contains(store.Pickable, c.Status) || len(c.WaitingOn) > 0:
				continue
			default:
				queued, ok = lastQueue(c.Activity)
			}
			if !anyQueuer && (!ok || queued.Actor.Kind == "agent") {
				continue
			}
			queue = append(queue, readyCard{listedCard{Card: c}, queued.At})
		}
		queues = append(queues, queue)
	}
	return cardListOut{Cards: interleave(queues)}, nil
}

// lastQueueBeneath returns the latest queue event of the tasks and bugs beneath the card key
// among cards, and whether there is one.
func lastQueueBeneath(cards []store.Card, key string) (store.Event, bool) {
	parent := make(map[string]string, len(cards))
	for _, c := range cards {
		if c.Parent != nil {
			parent[c.Key] = *c.Parent
		}
	}
	var latest store.Event
	found := false
	for _, c := range cards {
		if c.Type != "task" && c.Type != "bug" {
			continue
		}
		under := false
		for p, ok := parent[c.Key]; ok && !under; p, ok = parent[p] {
			under = p == key
		}
		if !under {
			continue
		}
		if e, ok := lastQueue(c.Activity); ok && (!found || e.At > latest.At) {
			latest, found = e, true
		}
	}
	return latest, found
}

// interleave merges queues, each in rank order, taking at each step the head queued earliest
// (on a tie, the one of the earlier queue), so one busy repository cannot fill the list.
func interleave(queues [][]readyCard) []listedCard {
	out := []listedCard{}
	for {
		next := -1
		for i, q := range queues {
			if len(q) > 0 && (next < 0 || q[0].queuedAt < queues[next][0].queuedAt) {
				next = i
			}
		}
		if next < 0 {
			return out
		}
		out = append(out, queues[next][0].listedCard)
		queues[next] = queues[next][1:]
	}
}

// lastQueue returns the latest queue event in activity, and whether there is one.
func lastQueue(activity []store.Event) (store.Event, bool) {
	for i := len(activity) - 1; i >= 0; i-- {
		if activity[i].Kind == "queue" {
			return activity[i], true
		}
	}
	return store.Event{}, false
}

var errMergeMoved = invalid("the merge check now runs on the server; add this repository's URL on the board (Repo setup)")

// syncRules is repo_sync before the home defaults: the server re-reads .cardout.yaml, or takes
// rules_yaml when it cannot read the repository or the default branch has none.
func (m *mcpTools) syncRules(ctx context.Context, in repoSyncIn, by store.Actor) (repoSyncOut, error) {
	st := m.st
	repo, err := findRepo(ctx, st, in.Repo)
	if err != nil {
		return repoSyncOut{}, err
	}
	if repo.URL != nil {
		var read bool
		if repo, read, err = m.mc.refresh(ctx, in.Repo); err != nil {
			return repoSyncOut{}, err
		}
		if read && (in.RulesYAML == "" || !rulesMissing(repo)) {
			rules, err := st.GetRules(ctx, in.Repo)
			return repoSyncOut{Repo: repo, Rules: rules, Source: rulesSource(repo),
				RulesFile: cmp.Or(deref(repo.RulesFile), rulesFileUnknown)}, err
		}
		if read {
			repo, rules, err := st.SyncRules(ctx, in.Repo, []byte(in.RulesYAML), store.SourceAgent, by)
			return repoSyncOut{Repo: repo, Rules: rules, Source: store.SourceAgent,
				RulesFile: store.RulesFileMissing}, err
		}
	}
	if in.RulesYAML == "" {
		return repoSyncOut{}, invalid("rules_yaml is required: the server cannot read repository " + in.Repo)
	}
	repo, rules, err := st.SyncRules(ctx, in.Repo, []byte(in.RulesYAML), store.SourceAgent, by)
	return repoSyncOut{Repo: repo, Rules: rules, Source: store.SourceAgent, RulesFile: rulesFileUnknown}, err
}
