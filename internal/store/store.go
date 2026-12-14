// Package store holds the cardout domain model and its persistence.
package store

import (
	"context"
	"errors"
	"io"
	"time"
)

type Actor struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Member is the login of the member whose agent token the agent acted with; "" otherwise.
	Member string `json:"member,omitempty"`
	// Token is the pick token an agent presents on a holder action; it is never stored or serialised.
	Token string `json:"-"`
}

type Event struct {
	At    string `json:"at"`
	Actor Actor  `json:"actor"`
	Kind  string `json:"kind"` // created | reorder | comment | close | status | edit | pick | release | renew | fail | pass | block | merge | rules | link | queue | unqueue
	Text  string `json:"text"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

// EventRef is the part of one event a card carries outside its activity log.
type EventRef struct {
	At    string `json:"at"`
	Actor Actor  `json:"actor"`
	Text  string `json:"text,omitempty"`
}

type Pick struct {
	At         string  `json:"at"` // when picked
	Agent      string  `json:"agent"`
	Model      *string `json:"model"`      // the model the holder reported at its pick, else nil
	LeaseUntil string  `json:"leaseUntil"` // last holder action + handle time
}

// System is the actor of server-side work such as the merge check.
var System = Actor{Kind: "system", Name: "merge-check"}

// Repo is a repository; its token is never present.
type Repo struct {
	Hash          string  `json:"hash"`
	Name          string  `json:"name"`
	NextID        int     `json:"nextId"`
	URL           *string `json:"url"` // null for legacy repos
	HasToken      bool    `json:"hasToken"`
	TokenSource   string  `json:"tokenSource"`   // TokenNone | TokenFromRepo | TokenFromLogin; never the token or the login
	DefaultBranch *string `json:"defaultBranch"` // discovered remotely; null until first read
	ReadStatus    string  `json:"readStatus"`    // "unknown" | "ok" | "unreadable" | "no_url"
	LastReadError *string `json:"lastReadError"`
	LastReadAt    *string `json:"lastReadAt"`
	RulesHash     *string `json:"rulesHash"`           // repo.hash in the last-read yaml; null when the file is missing or has no hash
	LastCheckAt   *string `json:"lastCheckAt"`         // last merge-check read; null when never checked or not readable
	NextCheckAt   *string `json:"nextCheckAt"`         // LastCheckAt + the rules' merge interval; null with LastCheckAt
	RulesFile     *string `json:"rulesFile"`           // RulesFilePresent | RulesFileMissing on the default branch at the last read; null until read
	RulesSource   *string `json:"rulesSource"`         // SourceRemote | SourceAgent of the rules in force; null when none were synced
	RulesSyncedBy *string `json:"rulesSyncedBy"`       // who synced the rules in force: an agent name, or merge-check for a remote read
	RulesSyncedAt *string `json:"rulesSyncedAt"`       // when the rules in force were synced
	Workspace     string  `json:"workspace,omitempty"` // the slug of the workspace owning the repo; "" for the default one
	NeedsRelink   bool    `json:"needsRelink"`         // a workspace import brought it in with no token and no installation; cleared by the first successful read

	TokenLogin string     `json:"-"` // the GitHub account whose token the repo borrows; "" = none
	CursorSHA  string     `json:"-"` // last scanned commit; "" = none
	CursorAt   *time.Time `json:"-"`
	CheckAt    *time.Time `json:"-"` // last remote read (last_check_at); nil = never
}

// Where a repo's token comes from.
const (
	TokenNone      = "none"  // no token: public reads only
	TokenFromRepo  = "repo"  // the repo's own token, set in Repo setup
	TokenFromLogin = "login" // borrowed from a signed-in GitHub account; a new sign-in renews it
)

// Read statuses of a repo; ReadNoURL is derived for a repo without a URL.
const (
	ReadUnknown    = "unknown"
	ReadOK         = "ok"
	ReadUnreadable = "unreadable"
	ReadNoURL      = "no_url"
)

// RepoRead records one remote read; an empty DefaultBranch keeps the stored value.
// The cursor is CursorSHA and CursorAt together: both set replace it, both empty keep it, one alone is Invalid.
// An empty RulesFile keeps the stored value.
type RepoRead struct {
	Status, Error, DefaultBranch, CursorSHA string
	CursorAt                                *time.Time
	RulesFile                               string
}

// Whether the last remote read found .cardout.yaml on the default branch.
const (
	RulesFilePresent = "present"
	RulesFileMissing = "missing"
)

// Sources of a rules sync.
const (
	SourceRemote = "remote" // read by the server
	SourceAgent  = "agent"  // MCP payload; kept while the default branch has no .cardout.yaml
)

type Card struct {
	Key       string   `json:"key"`
	ShortKey  string   `json:"shortKey"` // CO-<ID>, the key without its repo hash; unique only within the repo
	Repo      string   `json:"repo"`
	ID        int      `json:"id"`
	Type      string   `json:"type"`
	Status    string   `json:"status"`
	Subject   string   `json:"subject"`
	Summary   string   `json:"summary"`
	AC        []string `json:"ac"`     // never nil: [] when empty
	Parent    *string  `json:"parent"` // null when none
	Rank      int      `json:"rank"`
	Pick      *Pick    `json:"pick"`
	Branch    *string  `json:"branch"`
	PR        *string  `json:"pr"`
	Agent     *string  `json:"agent"` // agent name prefix that may pick it; null = any agent
	Model     *string  `json:"model"` // model the working sub-agent should use; null = the coordinator's choice
	Issue     *Issue   `json:"issue"` // the GitHub issue it was imported from; null = none
	CreatedAt string   `json:"createdAt"`
	UpdatedAt string   `json:"updatedAt"`
	// Activity is the card's log, ordered by insertion (seq), on a read or write of one card: never
	// nil there. A list or tree does not load it: nil, and no key in JSON.
	Activity []Event `json:"activity,omitzero"`
	// LastQueue is the card's latest queue event, kept when it is unqueued; nil when never queued.
	LastQueue *EventRef `json:"lastQueue,omitempty"`
	// LastBlock is the latest event that moved the card into blocked, with its text; nil unless blocked.
	LastBlock *EventRef `json:"lastBlock,omitempty"`

	PassedAt       *string  `json:"passedAt"` // null until card_pass
	VerifyFailures int      `json:"verifyFailures"`
	ReviewRounds   int      `json:"reviewRounds"` // "Request changes" handbacks since it last left blocked
	Routine        bool     `json:"routine"`      // a task that starts over from initial each time a round of it ends
	Round          int      `json:"round"`        // rounds of a routine task finished so far
	MergeChecks    int      `json:"mergeChecks"`
	MergeDueAt     *string  `json:"mergeDueAt"` // null unless passed
	VerifyBase     *string  `json:"verifyBase"` // default-branch head when the card last entered verifying; null when unknown
	StackedOn      *string  `json:"stackedOn"`  // the card whose branch this one is stacked on; null when none
	BlockCause     *string  `json:"blockCause"` // why the card is blocked (Block*); null unless blocked
	DependsOn      []string `json:"dependsOn"`  // the cards this one waits on before it is dispatched; never nil
	// WaitingOn are the DependsOn of an initial or queued card that have neither passed nor merged;
	// derived, never nil, and empty once the card has started.
	WaitingOn []string `json:"waitingOn"`
	// ClosedDeps are the WaitingOn that were closed having neither passed nor merged: they never
	// pass, so the card waits until a human changes its dependencies. One closed after it passed
	// or merged counts as done.
	// Derived, never nil.
	ClosedDeps []string `json:"closedDeps"`
	Derived    bool     `json:"derived"` // true for epic/story status (D4); false for an empty goal
	// HierarchyViolation says why the card sits beneath a parent the hierarchy does not allow, a
	// placement filed before the rule was enforced; derived, null when it sits where it may.
	HierarchyViolation *string `json:"hierarchyViolation"`

	// PickToken is the holder's token, set only on the card PickCard returns; only its hash is stored.
	PickToken string `json:"-"`
}

// Issue is the GitHub issue a card is linked to.
type Issue struct {
	Number int        `json:"number"`
	URL    string     `json:"url"`
	Sync   *SyncState `json:"sync,omitempty"` // the last sync attempt's failure; absent while the sync is healthy
}

// SyncState is a failing sync of a card to its GitHub issue.
type SyncState struct {
	Error    string `json:"error"`    // why the last attempt failed; never a token
	Attempts int    `json:"attempts"` // failed attempts in a row
	NextAt   string `json:"nextAt"`   // when the next attempt is due
}

// IssueSync is one card's pending sync to its linked GitHub issue: the events after its sync cursor.
type IssueSync struct {
	Key, Repo string
	Workspace int64 // the id of the workspace owning Repo
	Issue     Issue
	Attempts  int         // failed attempts in a row so far
	Events    []SyncEvent // in order; never empty
}

// SyncEvent is an activity event with its position in the activity log.
type SyncEvent struct {
	Seq int64
	Event
}

// NewIssue is one GitHub issue to import as an initial card.
type NewIssue struct {
	Issue
	Type, Subject, Summary string
}

// IssueImport is what ImportIssues did.
type IssueImport struct {
	Imported []Card `json:"imported"` // the new cards, in rank order; never nil
	Skipped  int    `json:"skipped"`  // issues already linked to a card of the repository
}

type NewTree struct {
	Type, Subject, Summary string
	AC                     []string
	Agent, Model           *string  // nil or blank = none
	DependsOn              []string // keys of existing cards, or refs of cards filed earlier in the same call, this one waits on
	Routine                bool     // a routine task; a task only
	Ref                    string   // batch-local label later cards of the same call name in DependsOn; empty = none, not stored
	Children               []NewTree
}

// MergeScan is one server-side merge check of a repo's due cards.
type MergeScan struct {
	Landed  []Landing         // cards whose trailer was found
	Checked []string          // due card keys checked; those not landed count a check
	Notes   map[string]string // key -> text appended to its not-landed check event
}

// Landing is a card whose trailer was found scanning from Base, its verify base at scan time (nil = none).
type Landing struct {
	Key  string
	Base *string
}

// Closed is a closed card with the keys, in rank order, of the open cards its close blocked
// because they were stacked on it, and of the passed ones whose merge checks a landed close
// started over; never nil.
type Closed struct {
	Card
	StackedBlocked   []string `json:"stackedBlocked"`
	StackedRestarted []string `json:"stackedRestarted"`
}

type MergeResult struct {
	Merged  []string `json:"merged"`  // landed → merged
	Counted []string `json:"counted"` // not landed, count+1, next due set
	Blocked []string `json:"blocked"` // count reached the limit
	Skipped []string `json:"skipped"` // closed, blocked, merged, unknown, not due, epic/story, waiting on its base
	// Restarted are passed cards stacked on a card that merged: their merge checks start over.
	Restarted []string `json:"restarted"`
}

// RunReport is a coordinator's report of one run over a repository.
type RunReport struct {
	ID     int64     `json:"id"`
	Repo   string    `json:"repo"`
	Agent  string    `json:"agent"`  // who filed it
	Run    string    `json:"run"`    // the run's name
	Reason string    `json:"reason"` // why the run ended
	Text   string    `json:"text"`   // Markdown; "" when none
	Cards  []RunCard `json:"cards"`  // never nil; in the given order
	At     string    `json:"at"`
}

// RunCard is the outcome of one card in a run.
type RunCard struct {
	Key     string `json:"key"`
	Outcome string `json:"outcome"`          // e.g. landed, passed, blocked, closed, skipped, failed
	Reason  string `json:"reason,omitempty"` // one line on why
}

// NewRunReport files a run report; Run "" takes the filing agent's name.
type NewRunReport struct {
	Repo, Run, Reason, Text string
	Cards                   []RunCard
}

type Node struct {
	Card     Card   `json:"card"`
	Children []Node `json:"children"` // never nil
}

// Block causes: why a card entered blocked, stored while it stays blocked.
const (
	BlockRetryLimit  = "retry_limit"  // verification failed blocked.max_retries times
	BlockMergeLimit  = "merge_limit"  // not landed after merge_check.limit merge checks
	BlockReviewLimit = "review_limit" // changes requested blocked.max_review_rounds times
	BlockMissingAC   = "missing_ac"   // picked without acceptance criteria under on_missing_ac
	BlockBaseClosed  = "base_closed"  // the card it is stacked on was closed before its trailer was seen landing
	BlockUnknown     = "unknown"      // any other way into blocked

	BlockQuestion    = "question"     // an agent needs a human to answer a question
	BlockProposal    = "proposal"     // an agent proposes work for a human to settle
	BlockGaps        = "gaps"         // a goal verification found unmet criteria
	BlockAgentFailed = "agent_failed" // an agent could not finish the work
	BlockRulesChange = "rules_change" // the work changes .cardout.yaml and waits on a human's review
)

// BlockCauses are every cause a blocked card may carry.
var BlockCauses = []string{BlockRetryLimit, BlockMergeLimit, BlockReviewLimit, BlockMissingAC, BlockBaseClosed, BlockUnknown,
	BlockQuestion, BlockProposal, BlockGaps, BlockAgentFailed, BlockRulesChange}

// AgentBlockCauses are the causes an agent may give when it blocks a card it holds; the other
// causes are the server's own.
var AgentBlockCauses = []string{BlockQuestion, BlockProposal, BlockGaps, BlockAgentFailed, BlockRulesChange}

var Statuses = []string{"initial", "queued", "planning", "processing", "verifying", "merged", "closed", "blocked"}

// Pickable are the statuses an agent may pick a task or bug in.
var Pickable = []string{"queued", "planning", "processing", "verifying"}

// OpenStatuses are the statuses that are not final: not merged, closed or blocked.
var OpenStatuses = []string{"initial", "queued", "planning", "processing", "verifying"}

var Types = []string{"epic", "story", "task", "bug"}

// CardFilter selects cards of one repo; an empty slice means no filter.
type CardFilter struct {
	Repo         string
	Status, Type []string
	Query        string // trimmed; "" = no filter; case-insensitive substring of subject or summary
}

// DefaultWorkspace is the id of the workspace slugged "default": it owns every repo created
// before workspaces, and every repo created without one.
const DefaultWorkspace int64 = 1

// NewRepo creates a repo; the hash is always generated.
type NewRepo struct {
	// Workspace owns the repo, and its URL must be free within it; 0 = the context's workspace
	// (InWorkspace), else DefaultWorkspace.
	Workspace int64
	URL       string  // required, parsed by ParseRepoURL
	Name      string  // "" -> DisplayName()
	Token     *string // github.com only; nil = none; non-nil with a nil box -> Invalid "set CARDOUT_SECRET to store a token"
	// TokenLogin links a GitHub account whose current token the repo reads with; github.com only,
	// mutually exclusive with Token, must name an existing account.
	TokenLogin *string
}

// GitHubAccount is a signed-in GitHub user and the OAuth token SignIn seals for it. OwnerEmail
// is the verified owner email a service-mode sign-in admitted it under ("" otherwise); it is
// stored on the new session, not the account.
type GitHubAccount struct {
	UserID                        int64 // GitHub's numeric user id, which a rename keeps
	Login, Name, AvatarURL, Token string
	OwnerEmail                    string
	// RefreshToken renews an expiring Token (a GitHub App's user token); "" when Token does not
	// expire. TokenExpiry and RefreshExpiry are zero when unknown or never.
	RefreshToken               string
	TokenExpiry, RefreshExpiry time.Time
}

// AccountGrant is a GitHub account's stored token with what renews it; see GitHubAccount.
// It is for the server's own GitHub calls only: never logged or returned.
type AccountGrant struct {
	Token, RefreshToken        string
	TokenExpiry, RefreshExpiry time.Time
}

// Session is a signed-in browser session; it never carries the token.
type Session struct {
	UserID    int64     `json:"userId"` // 0 for an account signed in before user ids were kept
	Login     string    `json:"login"`
	Name      string    `json:"name"`
	AvatarURL string    `json:"avatarUrl"`
	ExpiresAt time.Time `json:"expiresAt"`
	// OwnerEmail is the verified owner email the session was admitted under; "" when none.
	OwnerEmail string `json:"-"`
}

// RepoPatch edits a repo; a false Set* field is unchanged.
type RepoPatch struct {
	SetURL   bool
	URL      string // set the URL only when it is NULL (a legacy repo); changing a URL that is set -> Invalid
	SetName  bool
	Name     string // blank -> the URL's DisplayName(); a repo without a URL -> Invalid
	SetToken bool
	Token    *string // nil clears the token; either way a linked account is unlinked
	// SetTokenLogin links the GitHub account TokenLogin to a github.com repo without a token of
	// its own: a repo with its own token, or linked to another account -> Conflict; relinking the
	// same account is a no-op. Not with SetToken.
	SetTokenLogin bool
	TokenLogin    string
}

type NewCard struct {
	Repo, Type, Subject, Summary string
	AC                           []string
	Parent                       *string
	Agent, Model                 *string  // nil or blank = none
	DependsOn                    []string // keys of the cards it waits on; a task or bug only
	Routine                      bool     // a routine task; a task only
	Place                        string   // "top" | "bottom"; "" -> "bottom"
	Issue                        *Issue   // set only by ImportIssues
}

// CardPatch edits a card; a nil field is unchanged.
type CardPatch struct {
	Subject, Summary, Type *string
	AC                     *[]string
	SetParent              bool // true -> Parent applies (nil clears the parent)
	Parent                 *string
	SetBranch              bool // true -> Branch applies (nil clears the branch)
	Branch                 *string
	SetPR                  bool // true -> PR applies (nil clears the pull request)
	PR                     *string
	SetAgent               bool // true -> Agent applies (nil or blank clears it)
	Agent                  *string
	SetModel               bool // true -> Model applies (nil or blank clears it)
	Model                  *string
	SetStackedOn           bool // true -> StackedOn applies (nil or blank clears it)
	StackedOn              *string
	DependsOn              *[]string // non-nil -> replaces the dependencies (empty clears them)
	Routine                *bool     // non-nil -> sets whether it is a routine task (a task only)
}

// Convert modes: how ConvertCard reshapes the cards beneath a card whose type changes level.
const (
	ModeDemote  = "demote"  // lower: each card beneath goes one level down
	ModeDetach  = "detach"  // either way: the cards beneath move to the card's parent
	ModeWrap    = "wrap"    // higher: a new card of the next level holds the cards beneath
	ModePromote = "promote" // higher: each card beneath goes one level up
)

// Convert asks ConvertCard for a card's new type, the mode that reshapes the cards beneath it
// ("" when it has none, or for task <-> bug) and whether only to report the changes.
type Convert struct {
	Type   string `json:"type"`
	Mode   string `json:"mode"`
	DryRun bool   `json:"dryRun"`
}

// Conversion is what ConvertCard changed, or would change in a dry run.
type Conversion struct {
	Key     string       `json:"key"`
	Repo    string       `json:"repo"`
	Type    string       `json:"type"`
	Mode    string       `json:"mode"`
	DryRun  bool         `json:"dryRun"`
	Changes []CardChange `json:"changes"` // in board order, never nil
}

// CardChange is one card whose type, parent or status a conversion changes; the status is the
// one the board shows, derived for an epic or story. A card the conversion creates (wrap) has
// Created set and no From values; in a dry run its Key is the key it would get.
type CardChange struct {
	Key        string  `json:"key"`
	Subject    string  `json:"subject"`
	Created    bool    `json:"created"`
	FromType   string  `json:"fromType"`
	ToType     string  `json:"toType"`
	FromParent *string `json:"fromParent"`
	ToParent   *string `json:"toParent"`
	FromStatus string  `json:"fromStatus"`
	ToStatus   string  `json:"toStatus"`
}

// Target is a move anchor; exactly one field is non-empty.
type Target struct{ Before, After string }

type Code string

const (
	Invalid   Code = "invalid"
	NotFound  Code = "not_found"
	CrossRepo Code = "cross_repo"
	Forbidden Code = "forbidden"
	Conflict  Code = "conflict"
	Busy      Code = "busy" // a write lock was not granted in time; retry later
	Quota     Code = "quota_exceeded"
	ReadOnly  Code = "read_only" // the workspace is over its plan past its grace period; see Settle
)

type Error struct {
	Code    Code
	Message string
}

func (e *Error) Error() string { return e.Message }

// CodeOf returns the store code of err, or "" when err is not a *Error.
func CodeOf(err error) Code {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Code
	}
	return ""
}

type Store interface {
	ListRepos(ctx context.Context) ([]Repo, error)
	PublicRepos(ctx context.Context) ([]Repo, error)           // seo.visibility public, ListRepos order; one query
	PublicRepo(ctx context.Context, hash string) (Repo, error) // NotFound unless it exists and is public
	CreateRepo(ctx context.Context, in NewRepo) (Repo, error)
	UpdateRepo(ctx context.Context, hash string, p RepoPatch) (Repo, error)
	// DeleteRepo removes, for a human only and in one transaction, repo hash with its cards, their
	// activity and dependencies, its run reports, rules and token. NotFound when there is no such repo.
	DeleteRepo(ctx context.Context, hash string, by Actor) error
	// RepoToken is the repo's own token, else the one it borrows from a linked GitHub account
	// while that account is a member of the repo's workspace (or of no one's, in a default
	// workspace without members), "" when none; for gitsrc only.
	RepoToken(ctx context.Context, hash string) (string, error)
	SetRepoRead(ctx context.Context, hash string, st RepoRead) error
	ListReadable(ctx context.Context) ([]Repo, error) // repos with a URL, ListRepos order
	ListCards(ctx context.Context, f CardFilter) ([]Card, error)
	Counts(ctx context.Context, repo string) (map[string]int, error)
	// Overview returns every repository in ListRepos order with its tasks' and bugs' counts per
	// OverviewStatuses status and its blocked ones, from set-based queries rather than one per repo.
	Overview(ctx context.Context) ([]RepoOverview, error)
	GetCard(ctx context.Context, key string) (Card, error)
	// ResolveKey returns the full key a short key CO-<ID> names: in repo when set, else the one card with that ID
	// (Invalid naming the candidates when several repos have one). Any other key comes back unchanged.
	ResolveKey(ctx context.Context, key, repo string) (string, error)
	Ancestors(ctx context.Context, key string) ([]Card, error)
	Tree(ctx context.Context, key string) (Node, error)
	CreateCard(ctx context.Context, in NewCard, by Actor) (Card, error)
	UpdateCard(ctx context.Context, key string, p CardPatch, by Actor) (Card, error)
	// ConvertCard changes a card's type and reshapes the cards beneath it as in.Mode says, so the
	// result keeps the hierarchy, in one transaction; in.DryRun reports the changes and writes none.
	ConvertCard(ctx context.Context, key string, in Convert, by Actor) (Conversion, error)
	MoveCard(ctx context.Context, key string, t Target, by Actor) ([]Card, error)
	Comment(ctx context.Context, key, text string, by Actor) (Card, error)
	// CloseCard ends a card with a reason; a merged card only a human may close. Closing a card
	// that never merged blocks the open cards stacked on it, listed in the result.
	CloseCard(ctx context.Context, key, text string, by Actor) (Closed, error)
	// CloseLanded is CloseCard for a card whose trailer the caller found on the default branch:
	// the open cards stacked on it are not blocked, and the passed ones start their merge checks
	// over as when it merges, listed in the result.
	CloseLanded(ctx context.Context, key, text string, by Actor) (Closed, error)
	// CloseMerged closes, for a human only, every card of repo whose status is merged, in rank
	// order, and returns them; none merged returns an empty list.
	CloseMerged(ctx context.Context, repo, text string, by Actor) ([]Card, error)
	Unblock(ctx context.Context, key, to, text string, by Actor) (Card, error)
	// QueueCard moves an initial, unpicked task or bug to queued; on an epic or story it moves every
	// such task or bug beneath it, in rank order. It returns the moved cards.
	QueueCard(ctx context.Context, key, text string, by Actor) ([]Card, error)
	// UnqueueCard is QueueCard's inverse: queued, unpicked cards back to initial.
	UnqueueCard(ctx context.Context, key, text string, by Actor) ([]Card, error)
	GetRules(ctx context.Context, repo string) (Rules, error)
	// SyncRules stores the rules parsed from text (nil = no .cardout.yaml: the defaults) as from source.
	// A remote sync with nil text keeps the rules in force when an agent sent them.
	SyncRules(ctx context.Context, repo string, text []byte, source string, by Actor) (Repo, Rules, error)
	// SyncDefaults stores the home defaults an agent sent with repo_sync (nil = none) and rebuilds the
	// rules in force: the built-in defaults, then these, then the repository's .cardout.yaml.
	SyncDefaults(ctx context.Context, repo string, defaults []byte, by Actor) (Repo, Rules, error)
	// RulesSources returns where each of RuleKeys in force comes from (FromBuiltIn, FromHome or
	// FromRepo; nil for rules synced before sources were kept) and, when a key comes from the home
	// defaults, the agent that sent them.
	RulesSources(ctx context.Context, repo string) (map[string]string, string, error)
	CreateTree(ctx context.Context, repo string, parent *string, root NewTree, by Actor) (Node, error) // one tx, appended at bottom in depth-first order
	// FileTrees files every root beneath parent as CreateTree does, all in one transaction: one bad
	// card files none. With queue, which only a person may ask for, each filed task, bug and empty
	// goal moves to queued with a queue event; without it they stay initial.
	FileTrees(ctx context.Context, repo string, parent *string, roots []NewTree, queue bool, by Actor) ([]Node, error)
	// ImportIssues files, for a human only and in one transaction, an initial card linked to each issue
	// that no card of repo links to yet, appended at the bottom in the given order; the rest are skipped.
	ImportIssues(ctx context.Context, repo string, issues []NewIssue, by Actor) (IssueImport, error)
	PickCard(ctx context.Context, key string, model *string, by Actor) (Card, error)
	ReleaseCard(ctx context.Context, key, text string, by Actor) (Card, error)
	RenewCard(ctx context.Context, key string, by Actor) (Card, error)
	SetStatus(ctx context.Context, key, to, text string, by Actor) (Card, error) // holder status move
	FailVerify(ctx context.Context, key, text string, by Actor) (Card, error)
	// RequestChanges hands a verifying task or bug whose pull request got "Request changes" back
	// to processing and counts a review round; at the rules' MaxReviewRounds it blocks the card.
	RequestChanges(ctx context.Context, key, text string, by Actor) (Card, error)
	PassCard(ctx context.Context, key, text string, by Actor) (Card, error)
	// BlockCard blocks a card the agent holds with cause, one of AgentBlockCauses or "" for
	// BlockUnknown; any other cause is Invalid.
	BlockCard(ctx context.Context, key, text, cause string, by Actor) (Card, error)
	LinkCard(ctx context.Context, key string, branch, pr *string, by Actor) (Card, error) // nil = unchanged; at least one set
	SetVerifyBase(ctx context.Context, key string, sha *string) error                     // after a move to verifying; plain update, no event
	// StackCard records the card key's branch as stacked on base's (nil clears it); an agent must
	// hold key. base must be another task or bug of the same repository that is not closed, and the
	// stack must not loop. While base is not merged the merge check waits on key.
	StackCard(ctx context.Context, key string, base *string, by Actor) (Card, error)
	// DependCard replaces the cards key waits on (empty clears them); an agent must hold key. Each
	// must be another task or bug of the same repository that is not closed, and no chain of
	// dependencies may loop. An initial or queued card is not dispatched (card_wait, PickCard)
	// until each has passed or merged.
	DependCard(ctx context.Context, key string, deps []string, by Actor) (Card, error)
	MergeDue(ctx context.Context, repo string) (due []Card, open []string, err error)
	MergeReport(ctx context.Context, repo string, landed, checked []string, by Actor) (MergeResult, error)
	// MergeDue's due cards are the passed verifying cards whose next check is due and the cards
	// blocked on a rules change (BlockRulesChange), which are due on every check.
	// MergeCheck is MergeReport for the server's scan: a landed card merges only while it is a passed
	// verifying card, or one blocked on a rules change, whose verify base is still the Base it was
	// scanned from; otherwise it is skipped. A card blocked on a rules change never counts a check.
	MergeCheck(ctx context.Context, repo string, scan MergeScan, by Actor) (MergeResult, error)
	// IssueSyncDue returns, oldest first and at most limit, the cards linked to a GitHub issue
	// that have events past their sync cursor and whose next attempt is due.
	IssueSyncDue(ctx context.Context, limit int) ([]IssueSync, error)
	// IssueSynced moves key's sync cursor forward to seq (never back) and clears a recorded
	// failure; cleared reports whether there was one.
	IssueSynced(ctx context.Context, key string, seq int64) (cleared bool, err error)
	// IssueSyncFailed records a failed sync of key with msg, counts the attempt and makes the
	// next one due at next.
	IssueSyncFailed(ctx context.Context, key, msg string, next time.Time) error
	// CreateRunReport files an agent's run report on repo (NotFound when it does not exist),
	// keeping only the newest MaxRunReports of the repository.
	CreateRunReport(ctx context.Context, in NewRunReport, by Actor) (RunReport, error)
	// ListRunReports returns repo's newest run reports first, at most limit (1..MaxRunReports).
	ListRunReports(ctx context.Context, repo string, limit int) ([]RunReport, error)
	// SignIn upserts the account with its new token and opens a session for ttl; it returns the cookie value.
	SignIn(ctx context.Context, a GitHubAccount, ttl time.Duration) (string, error)
	Session(ctx context.Context, cookie string) (Session, error)     // NotFound when missing or expired
	SessionToken(ctx context.Context, cookie string) (string, error) // the session account's token; NotFound as Session
	// AccountGrant is the stored token of the GitHub account login with its refresh token and
	// expiries; NotFound when there is no such account.
	AccountGrant(ctx context.Context, login string) (AccountGrant, error)
	// SetAccountGrant replaces login's grant with g when its stored refresh token is still
	// prevRefresh; renewed is false, and nothing changes, when another renewal or a sign-in
	// came first. NotFound when there is no such account.
	SetAccountGrant(ctx context.Context, login, prevRefresh string, g AccountGrant) (renewed bool, err error)
	// OwnerLogin is the login and user id of the newest session admitted under ownerEmail
	// (case-insensitive); "" and 0 when none.
	OwnerLogin(ctx context.Context, ownerEmail string) (string, int64, error)
	// SignOut ends the session; forgetToken also deletes the account, its sessions and its repo links. Idempotent.
	SignOut(ctx context.Context, cookie string, forgetToken bool) error
	// Ready reports whether the database answers and its schema is the one this binary embeds.
	// ListWorkspaces returns the default workspace first, then those user (a GitHub user id) is
	// a member of, by creation.
	ListWorkspaces(ctx context.Context, user int64) ([]Workspace, error)
	CreateWorkspace(ctx context.Context, in NewWorkspace) (Workspace, error)
	// DeleteWorkspace removes workspace slug with every repo in it and their data, in one tx;
	// only an owner of it (user) who confirms the slug may.
	DeleteWorkspace(ctx context.Context, slug, confirm string, user int64) error
	// MultiWorkspace reports whether the store can hold more than the default workspace.
	MultiWorkspace() bool
	// MemberOf counts the workspaces user is a member of; a row kept from before user ids
	// counts for login.
	MemberOf(ctx context.Context, user int64, login string) (int, error)
	// ListMembers returns workspace's members, owners first, then by login.
	ListMembers(ctx context.Context, workspace int64) ([]Member, error)
	// AddMember adds m to workspace as the caller of role by: Forbidden unless by is owner or
	// admin, or when an admin adds an owner; Conflict when m.UserID is already a member.
	AddMember(ctx context.Context, workspace int64, by string, m Member) (Member, error)
	// SetMemberRole changes user's role in workspace: NotFound when not a member, Forbidden as
	// AddMember and when an admin changes an owner, Conflict when it demotes the last owner.
	SetMemberRole(ctx context.Context, workspace int64, by string, user int64, role string) (Member, error)
	// RemoveMember removes user from workspace and revokes their agent tokens in it, with the
	// errors of SetMemberRole.
	RemoveMember(ctx context.Context, workspace int64, by string, user int64) error
	// ListGrants returns workspace's repo grants by subject kind, subject and repo.
	ListGrants(ctx context.Context, workspace int64) ([]Grant, error)
	// SetGrant gives g.Subject g.Access to g.Repo, replacing an earlier grant of that repo:
	// Invalid for a bad kind, subject or access, NotFound when the member or the repo is not
	// in workspace.
	SetGrant(ctx context.Context, workspace int64, g Grant) (Grant, error)
	// RemoveGrant takes subject's grant of repo back; NotFound when there is none.
	RemoveGrant(ctx context.Context, workspace int64, kind, subject, repo string) error
	// RepoAccess is subject's access to repo in workspace: AccessRead, AccessWrite or "" for none.
	RepoAccess(ctx context.Context, workspace int64, kind, subject, repo string) (string, error)
	// RepoWorkspace is the id of the workspace owning repo hash, whatever ctx is scoped to;
	// NotFound when there is no such repo.
	RepoWorkspace(ctx context.Context, hash string) (int64, error)
	// CreateAgentToken gives member in.UserID of workspace a new agent token and returns it with
	// its value, which is not kept: Invalid for a bad name, access, lifetime or repos, NotFound
	// when the member is not in workspace or a repo is not one they may reach, Quota past
	// MaxMemberTokens.
	CreateAgentToken(ctx context.Context, workspace int64, in NewAgentToken) (AgentToken, string, error)
	// ListAgentTokens returns user's agent tokens in workspace, newest first, expired ones too.
	ListAgentTokens(ctx context.Context, workspace, user int64) ([]AgentToken, error)
	// RevokeAgentToken deletes user's agent token id in workspace; NotFound when it is not theirs.
	RevokeAgentToken(ctx context.Context, workspace, user, id int64) error
	// AgentTokenAuth returns the live agent token of value with its member's current role, and
	// records its use; NotFound when it is unknown, expired, revoked or its member is gone.
	AgentTokenAuth(ctx context.Context, value string) (TokenAuth, error)
	// EnsureOwner makes user (login) an owner of workspace, adding them when missing.
	EnsureOwner(ctx context.Context, workspace, user int64, login string) error
	// CheckGitHost fails with Invalid when a repo in workspace slug ("" = default) may not use
	// host, and with NotFound when there is no such workspace; see WithGitHosts.
	CheckGitHost(ctx context.Context, workspace, host string) error
	WorkspaceID(ctx context.Context, slug string) (int64, error) // NotFound when missing; "" = default
	// SetPlan defines plan p.Name or changes its limits: Invalid for a bad name or limit,
	// Conflict for a built-in plan (PlanFree, PlanUnlimited).
	SetPlan(ctx context.Context, p Plan) (Plan, error)
	// AssignPlan puts workspace slug ("" = default) on plan; NotFound when either is missing.
	AssignPlan(ctx context.Context, slug, plan string) (WorkspacePlan, error)
	// WorkspacePlan is workspace's plan with its usage and state; NotFound when it is missing.
	WorkspacePlan(ctx context.Context, workspace int64) (WorkspacePlan, error)
	// LinkInstallation links GitHub App installation in.ID, on account in.Account, to workspace,
	// replacing the one it had: Invalid for a bad id or account, Conflict when another workspace
	// has linked it.
	LinkInstallation(ctx context.Context, workspace int64, in Installation) (Installation, error)
	// WorkspaceInstallation is the installation linked to workspace; NotFound when none.
	WorkspaceInstallation(ctx context.Context, workspace int64) (Installation, error)
	// InstallationWorkspace is the id of the workspace installation id is linked to, whatever
	// ctx is scoped to; NotFound when none.
	InstallationWorkspace(ctx context.Context, id int64) (int64, error)
	// WebhookDeliverySeen reports, recording nothing, whether webhook delivery id was recorded
	// within WebhookReplayWindow. Invalid for an empty or overlong id.
	WebhookDeliverySeen(ctx context.Context, id string) (seen bool, err error)
	// WebhookDelivery records webhook delivery id, once its event was handled, and reports whether
	// it is new: false when the same id was recorded within WebhookReplayWindow. Invalid for an
	// empty or overlong id.
	WebhookDelivery(ctx context.Context, id string) (fresh bool, err error)
	// SettleWorkspaces moves every workspace to the state its usage and plan call for now (see
	// StateGrace) and returns the ones whose state changed.
	SettleWorkspaces(ctx context.Context) ([]WorkspacePlan, error)
	// ListAudit returns workspace's audit log (0 = the server-wide rows), newest first, the rows
	// before seq before (0 = from the newest), at most limit (DefaultAuditPage when 0 or less,
	// MaxAuditPage at most). The rows are written by each change's own transaction, as the actor
	// AuditAs put in its ctx, and stay until their workspace is deleted.
	ListAudit(ctx context.Context, workspace, before int64, limit int) (AuditPage, error)
	// ExportWorkspace returns workspace's board file (its repositories, cards and rules, without
	// tokens, sessions, members, grants or installations) and records the export in its audit
	// log. NotFound when ctx is scoped to another workspace.
	ExportWorkspace(ctx context.Context, workspace int64) (BoardFile, error)
	// ImportWorkspace reads a board file from r into workspace, whatever workspace the file
	// names, within its plan; a hash another workspace holds is refused, and one workspace
	// already holds only with OnConflictReplace and Confirm naming its slug. A dry run answers
	// the preview and writes nothing; every other import, refused or not, is in its audit log.
	// A failure to read r wraps the reader's error. NotFound when ctx is scoped to another workspace.
	ImportWorkspace(ctx context.Context, workspace int64, r io.Reader, opt WorkspaceImport) (ImportPreview, error)
	Ready(ctx context.Context) error
	Close() error
}

// Text limits, in runes after trimming surrounding whitespace.
const (
	MaxRepoName  = 200
	MaxToken     = 1000
	MaxSubject   = 200
	MaxSummary   = 20000
	MaxQuery     = 200
	MaxACItems   = 100
	MaxACItem    = 1000
	MaxEventText = 20000 // comment, close and unblock reasons
	MaxAgentName = 100   // empty -> Invalid
	MaxBranch    = 200
	MaxPR        = 2000
	MaxCardAgent = 40  // a card's agent name prefix
	MaxModel     = 100 // a card's model
	MaxDepends   = 50  // keys in a card's dependsOn
)

// Run report limits, in runes after trimming, and the reports kept per repository.
const (
	MaxRunName    = 100
	MaxRunReason  = 1000
	MaxRunText    = 20000
	MaxRunCards   = 200
	MaxRunOutcome = 40
	MaxRunReports = 100
)

// CreateTree limits: cards per tree and levels, the root being level 1.
const (
	MaxTreeNodes = 200
	MaxTreeDepth = 3 // epic, story, task: the deepest the hierarchy allows
)
