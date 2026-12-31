// The cards of a board, their rules, and the merge check, issue sync and run reports beside them.

package store

import (
	"context"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// CardReader reads cards and the shapes built from them.
type CardReader interface {
	ListCards(ctx context.Context, f core.CardFilter) ([]core.Card, error)
	// ListCardsPage returns a page of at most limit of the cards ListCards returns (DefaultCardPage
	// when limit is 0 or less, MaxCardPage at most), those after cursor: "" from the first card,
	// else the Next of an earlier page; any other cursor is Invalid.
	ListCardsPage(ctx context.Context, f core.CardFilter, limit int, cursor string) (core.CardPage, error)
	Counts(ctx context.Context, repo string) (map[string]int, error)
	// Overview returns every repository in ListRepos order with its tasks' and bugs' counts per
	// OverviewStatuses status and its blocked ones, from set-based queries rather than one per repo.
	Overview(ctx context.Context) ([]core.RepoOverview, error)
	GetCard(ctx context.Context, key string) (core.Card, error)
	// ResolveKey returns the full key a short key CO-<ID> names: in repo when set, else the one card with that ID
	// (Invalid naming the candidates when several repos have one). Any other key comes back unchanged.
	ResolveKey(ctx context.Context, key, repo string) (string, error)
	// Ancestors returns the cards above key, the root first.
	Ancestors(ctx context.Context, key string) ([]core.Card, error)
	// Tree returns key with every card beneath it.
	Tree(ctx context.Context, key string) (core.Node, error)
}

// CardWriter files cards and makes the changes that need no pick: edits, reordering, queueing
// and closing.
type CardWriter interface {
	CreateCard(ctx context.Context, in core.NewCard, by core.Actor) (core.Card, error)
	// CreateTree files root and the cards beneath it under parent in one transaction, appended at
	// the bottom in depth-first order.
	CreateTree(ctx context.Context, repo string, parent *string, root core.NewTree, by core.Actor) (core.Node, error)
	// FileTrees files every root beneath parent as CreateTree does, all in one transaction: one bad
	// card files none. With queue, which only a person may ask for, each filed task, bug and empty
	// goal moves to queued with a queue event; without it they stay initial.
	FileTrees(ctx context.Context, repo string, parent *string, roots []core.NewTree, queue bool, by core.Actor) ([]core.Node, error)
	UpdateCard(ctx context.Context, key string, p core.CardPatch, by core.Actor) (core.Card, error)
	// PreviewEdit checks that an agent may edit key's text and returns the edit p makes, writing nothing.
	PreviewEdit(ctx context.Context, key string, p core.TextPatch) (core.CardEdit, error)
	// EditCard writes e.After to key for an agent once a person confirmed e; Conflict when the card's
	// text is no longer e.Before.
	EditCard(ctx context.Context, key string, e core.CardEdit, by core.Actor) (core.Card, error)
	// ConvertCard changes a card's type and reshapes the cards beneath it as in.Mode says, so the
	// result keeps the hierarchy, in one transaction; in.DryRun reports the changes and writes none.
	ConvertCard(ctx context.Context, key string, in core.Convert, by core.Actor) (core.Conversion, error)
	// MoveCard puts key before or after another card of its repository and returns the
	// repository's cards in the new order. It writes the moved card's rank alone unless no rank
	// is left between its new neighbours: then every card of the repository is ranked again.
	MoveCard(ctx context.Context, key string, t core.Target, by core.Actor) (core.Moved, error)
	Comment(ctx context.Context, key, text string, by core.Actor) (core.Card, error)
	// Reply records text on any card but a closed one as an agent that does not hold it, as a reply
	// event; the card's pick and lease stay as they are. Forbidden for the agent that holds it.
	Reply(ctx context.Context, key, text string, by core.Actor) (core.Card, error)
	// QueueCard moves an initial, unpicked task or bug to queued; on an epic or story it moves every
	// such task or bug beneath it, in rank order. It returns the moved cards.
	QueueCard(ctx context.Context, key, text string, by core.Actor) ([]core.Card, error)
	// UnqueueCard is QueueCard's inverse: queued, unpicked cards back to initial.
	UnqueueCard(ctx context.Context, key, text string, by core.Actor) ([]core.Card, error)
	Unblock(ctx context.Context, key, to, text string, by core.Actor) (core.Card, error)
	// CloseCard ends a card with a reason; a merged card only a human may close. Closing a card
	// that never merged blocks the open cards stacked on it, listed in the result.
	CloseCard(ctx context.Context, key, text string, by core.Actor) (core.Closed, error)
	// CloseLanded is CloseCard for a card whose trailer the caller found on the default branch:
	// the open cards stacked on it are not blocked, and the passed ones start their merge checks
	// over as when it merges, listed in the result.
	CloseLanded(ctx context.Context, key, text string, by core.Actor) (core.Closed, error)
	// CloseMerged closes, for a human only, every card of repo whose status is merged, in rank
	// order, and returns them; none merged returns an empty list.
	CloseMerged(ctx context.Context, repo, text string, by core.Actor) ([]core.Card, error)
}

// Holder is the work on a picked card: taking it, keeping it, moving it through its statuses
// and saying what it links to and waits on.
type Holder interface {
	PickCard(ctx context.Context, key string, model *string, by core.Actor) (core.Card, error)
	ReleaseCard(ctx context.Context, key, text string, by core.Actor) (core.Card, error)
	RenewCard(ctx context.Context, key string, by core.Actor) (core.Card, error)
	// SetStatus is the holder's move of its card to another status. skills are the ones run in the
	// step it leaves, checked and logged on a move out of planning or processing only. A move by
	// SetStatus, FailVerify or RequestChanges into a step for another agent or model ends the
	// holder's pick and returns the card with HandedOver set.
	SetStatus(ctx context.Context, key, to, text string, by core.Actor, skills ...string) (core.Card, error)
	FailVerify(ctx context.Context, key, text string, by core.Actor) (core.Card, error)
	// RequestChanges hands a verifying task or bug whose pull request got "Request changes" back
	// to processing and counts a review round; at the rules' MaxReviewRounds it blocks the card.
	RequestChanges(ctx context.Context, key, text string, by core.Actor) (core.Card, error)
	// PassCard passes a verifying card; skills are the ones run in its verify step.
	PassCard(ctx context.Context, key, text string, by core.Actor, skills ...string) (core.Card, error)
	// BlockCard blocks a card the agent holds with cause, one of AgentBlockCauses or "" for
	// BlockUnknown; any other cause is Invalid.
	BlockCard(ctx context.Context, key, text, cause string, by core.Actor) (core.Card, error)
	// LinkCard sets the card's branch and pull request; nil leaves one unchanged, and at least
	// one must be set.
	LinkCard(ctx context.Context, key string, branch, pr *string, by core.Actor) (core.Card, error)
	// StackCard records the card key's branch as stacked on base's (nil clears it); an agent must
	// hold key. base must be another task or bug of the same repository that is not closed, and the
	// stack must not loop. While base is not merged the merge check waits on key.
	StackCard(ctx context.Context, key string, base *string, by core.Actor) (core.Card, error)
	// DependCard replaces the cards key waits on (empty clears them); an agent must hold key. Each
	// must be another task or bug of the same repository that is not closed, and no chain of
	// dependencies may loop. An initial or queued card is not dispatched (card_wait, PickCard)
	// until each has passed or merged.
	DependCard(ctx context.Context, key string, deps []string, by core.Actor) (core.Card, error)
}

// Rules is a repository's rules: the ones in force and where each came from.
type Rules interface {
	GetRules(ctx context.Context, repo string) (core.Rules, error)
	// SyncRules stores the rules parsed from text (nil = no .cardout.yaml: the defaults) as from source.
	// A remote sync with nil text keeps the rules in force when an agent sent them.
	SyncRules(ctx context.Context, repo string, text []byte, source string, by core.Actor) (core.Repo, core.Rules, error)
	// SyncDefaults stores the home defaults an agent sent with repo_sync (nil = none) and rebuilds the
	// rules in force: the built-in defaults, then these, then the repository's .cardout.yaml.
	SyncDefaults(ctx context.Context, repo string, defaults []byte, by core.Actor) (core.Repo, core.Rules, error)
	// CheckDefaults answers invalid, saying how to replace them, when the stored home defaults no
	// longer parse, as after a server update that added a limit.
	CheckDefaults(ctx context.Context, repo string) error
	// RulesSources returns where each of RuleKeys in force comes from (FromBuiltIn, FromHome or
	// FromRepo; nil for rules synced before sources were kept) and, when a key comes from the home
	// defaults, the agent that sent them.
	RulesSources(ctx context.Context, repo string) (map[string]string, string, error)
}

// Merges is the merge check's side of the cards.
type Merges interface {
	// MergeDue returns repo's due cards (the passed verifying cards whose next check is due, and
	// the cards blocked on a rules change, BlockRulesChange, which are due on every check) and the
	// keys of its tasks and bugs that have not reached an end yet.
	MergeDue(ctx context.Context, repo string) (due []core.Card, open []string, err error)
	// MergeReport merges repo's landed cards and counts a check for the other checked ones.
	MergeReport(ctx context.Context, repo string, landed, checked []string, by core.Actor) (core.MergeResult, error)
	// MergeCheck is MergeReport for the server's scan: a landed card merges only while it is a passed
	// verifying card, or one blocked on a rules change, whose verify base is still the Base it was
	// scanned from; otherwise it is skipped. A card blocked on a rules change never counts a check.
	MergeCheck(ctx context.Context, repo string, scan core.MergeScan, by core.Actor) (core.MergeResult, error)
}

// Issues files cards from GitHub issues.
type Issues interface {
	// ImportIssues files, for a human only and in one transaction, an initial card linked to each issue
	// that no card of repo links to yet, appended at the bottom in the given order; the rest are skipped.
	// An issue whose marker names a card of repo by key and nonce files none either when the card has
	// an issue, or waits for one and may have created this one: it is then linked to that card.
	ImportIssues(ctx context.Context, repo string, issues []core.NewIssue, by core.Actor) (core.IssueImport, error)
}

// IssueSync is the state of the job that creates a card's GitHub issue and mirrors its events there.
type IssueSync interface {
	// IssueSyncDue returns, oldest first and at most limit, the cards linked to a GitHub issue
	// that have events past their sync cursor and whose next attempt is due. The cards of a repo
	// that is not approved wait for its approval, with no failed attempt.
	IssueSyncDue(ctx context.Context, limit int) ([]core.IssueSync, error)
	// IssueSynced moves key's sync cursor forward to seq (never back) and clears a recorded
	// failure; cleared reports whether there was one.
	IssueSynced(ctx context.Context, key string, seq int64) (cleared bool, err error)
	// IssueSyncFailed records a failed sync of key with msg, counts the attempt and makes the
	// next one due at next.
	IssueSyncFailed(ctx context.Context, key, msg string, next time.Time) error

	// IssueCreateDue returns the cards waiting for a GitHub issue, in approved repositories in mode
	// all, or of repo alone unless it is "", whose next attempt is due: at most perRepo a repository,
	// in card id order, and limit in all, every repository's first card before any second one.
	IssueCreateDue(ctx context.Context, repo string, perRepo, limit int) ([]core.IssueCreate, error)
	// IssuesWaiting returns how many cards of repositories in mode all wait for a GitHub issue, due
	// or not.
	IssuesWaiting(ctx context.Context) (int, error)
	// IssueCreating records that a create of key's issue starts now; ok is false, and nothing is
	// written, when the card no longer waits for one or its repository is no longer approved or in
	// mode all.
	IssueCreating(ctx context.Context, key string) (ok bool, err error)
	// IssueCreated links key to issue and clears the started create and any recorded failure, also
	// when the card stopped waiting meanwhile. A card already linked is left alone. When another card
	// of the repository holds the number, key stops waiting and the error is Conflict: do not retry.
	IssueCreated(ctx context.Context, key string, issue core.Issue) error
	// IssueCreateFailed records a failed create as IssueSyncFailed does, unless key no longer waits
	// for an issue. maybe says the issue may have been created all the same: the start of the create
	// is kept, else it is cleared.
	IssueCreateFailed(ctx context.Context, key, msg string, next time.Time, maybe bool) error
	// IssueCreateHold makes every waiting card of repo due no earlier than until, counting no
	// attempt and recording no failure. refused is the card whose create was refused, so that no issue
	// was made and its started create is cleared, or "" for none. held is how many cards were due earlier.
	IssueCreateHold(ctx context.Context, repo string, until time.Time, refused string) (held int, err error)
}

// RunReports is the reports agents file about their runs.
type RunReports interface {
	// CreateRunReport files an agent's run report on repo (NotFound when it does not exist),
	// keeping only the newest MaxRunReports of the repository.
	CreateRunReport(ctx context.Context, in core.NewRunReport, by core.Actor) (core.RunReport, error)
	// ListRunReports returns repo's newest run reports first, at most limit (1..MaxRunReports).
	ListRunReports(ctx context.Context, repo string, limit int) ([]core.RunReport, error)
}
