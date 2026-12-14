// Package store is cardout's persistence: the Store the server works with and its SQL implementation.
package store

import (
	"context"
	"io"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

type Store interface {
	ListRepos(ctx context.Context) ([]core.Repo, error)
	PublicRepos(ctx context.Context) ([]core.Repo, error)           // seo.visibility public, ListRepos order; one query
	PublicRepo(ctx context.Context, hash string) (core.Repo, error) // NotFound unless it exists and is public
	CreateRepo(ctx context.Context, in core.NewRepo) (core.Repo, error)
	UpdateRepo(ctx context.Context, hash string, p core.RepoPatch) (core.Repo, error)
	// DeleteRepo removes, for a human only and in one transaction, repo hash with its cards, their
	// activity and dependencies, its run reports, rules and token. NotFound when there is no such repo.
	DeleteRepo(ctx context.Context, hash string, by core.Actor) error
	// RepoToken is the repo's own token, else the one it borrows from a linked GitHub account
	// while that account is a member of the repo's workspace (or of no one's, in a default
	// workspace without members), "" when none; for gitsrc only.
	RepoToken(ctx context.Context, hash string) (string, error)
	SetRepoRead(ctx context.Context, hash string, st core.RepoRead) error
	ListReadable(ctx context.Context) ([]core.Repo, error) // repos with a URL, ListRepos order
	ListCards(ctx context.Context, f core.CardFilter) ([]core.Card, error)
	Counts(ctx context.Context, repo string) (map[string]int, error)
	// Overview returns every repository in ListRepos order with its tasks' and bugs' counts per
	// OverviewStatuses status and its blocked ones, from set-based queries rather than one per repo.
	Overview(ctx context.Context) ([]core.RepoOverview, error)
	GetCard(ctx context.Context, key string) (core.Card, error)
	// ResolveKey returns the full key a short key CO-<ID> names: in repo when set, else the one card with that ID
	// (Invalid naming the candidates when several repos have one). Any other key comes back unchanged.
	ResolveKey(ctx context.Context, key, repo string) (string, error)
	Ancestors(ctx context.Context, key string) ([]core.Card, error)
	Tree(ctx context.Context, key string) (core.Node, error)
	CreateCard(ctx context.Context, in core.NewCard, by core.Actor) (core.Card, error)
	UpdateCard(ctx context.Context, key string, p core.CardPatch, by core.Actor) (core.Card, error)
	// ConvertCard changes a card's type and reshapes the cards beneath it as in.Mode says, so the
	// result keeps the hierarchy, in one transaction; in.DryRun reports the changes and writes none.
	ConvertCard(ctx context.Context, key string, in core.Convert, by core.Actor) (core.Conversion, error)
	MoveCard(ctx context.Context, key string, t core.Target, by core.Actor) ([]core.Card, error)
	Comment(ctx context.Context, key, text string, by core.Actor) (core.Card, error)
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
	Unblock(ctx context.Context, key, to, text string, by core.Actor) (core.Card, error)
	// QueueCard moves an initial, unpicked task or bug to queued; on an epic or story it moves every
	// such task or bug beneath it, in rank order. It returns the moved cards.
	QueueCard(ctx context.Context, key, text string, by core.Actor) ([]core.Card, error)
	// UnqueueCard is QueueCard's inverse: queued, unpicked cards back to initial.
	UnqueueCard(ctx context.Context, key, text string, by core.Actor) ([]core.Card, error)
	GetRules(ctx context.Context, repo string) (core.Rules, error)
	// SyncRules stores the rules parsed from text (nil = no .cardout.yaml: the defaults) as from source.
	// A remote sync with nil text keeps the rules in force when an agent sent them.
	SyncRules(ctx context.Context, repo string, text []byte, source string, by core.Actor) (core.Repo, core.Rules, error)
	// SyncDefaults stores the home defaults an agent sent with repo_sync (nil = none) and rebuilds the
	// rules in force: the built-in defaults, then these, then the repository's .cardout.yaml.
	SyncDefaults(ctx context.Context, repo string, defaults []byte, by core.Actor) (core.Repo, core.Rules, error)
	// RulesSources returns where each of RuleKeys in force comes from (FromBuiltIn, FromHome or
	// FromRepo; nil for rules synced before sources were kept) and, when a key comes from the home
	// defaults, the agent that sent them.
	RulesSources(ctx context.Context, repo string) (map[string]string, string, error)
	CreateTree(ctx context.Context, repo string, parent *string, root core.NewTree, by core.Actor) (core.Node, error) // one tx, appended at bottom in depth-first order
	// FileTrees files every root beneath parent as CreateTree does, all in one transaction: one bad
	// card files none. With queue, which only a person may ask for, each filed task, bug and empty
	// goal moves to queued with a queue event; without it they stay initial.
	FileTrees(ctx context.Context, repo string, parent *string, roots []core.NewTree, queue bool, by core.Actor) ([]core.Node, error)
	// ImportIssues files, for a human only and in one transaction, an initial card linked to each issue
	// that no card of repo links to yet, appended at the bottom in the given order; the rest are skipped.
	ImportIssues(ctx context.Context, repo string, issues []core.NewIssue, by core.Actor) (core.IssueImport, error)
	PickCard(ctx context.Context, key string, model *string, by core.Actor) (core.Card, error)
	ReleaseCard(ctx context.Context, key, text string, by core.Actor) (core.Card, error)
	RenewCard(ctx context.Context, key string, by core.Actor) (core.Card, error)
	SetStatus(ctx context.Context, key, to, text string, by core.Actor) (core.Card, error) // holder status move
	FailVerify(ctx context.Context, key, text string, by core.Actor) (core.Card, error)
	// RequestChanges hands a verifying task or bug whose pull request got "Request changes" back
	// to processing and counts a review round; at the rules' MaxReviewRounds it blocks the card.
	RequestChanges(ctx context.Context, key, text string, by core.Actor) (core.Card, error)
	PassCard(ctx context.Context, key, text string, by core.Actor) (core.Card, error)
	// BlockCard blocks a card the agent holds with cause, one of AgentBlockCauses or "" for
	// BlockUnknown; any other cause is Invalid.
	BlockCard(ctx context.Context, key, text, cause string, by core.Actor) (core.Card, error)
	LinkCard(ctx context.Context, key string, branch, pr *string, by core.Actor) (core.Card, error) // nil = unchanged; at least one set
	SetVerifyBase(ctx context.Context, key string, sha *string) error                               // after a move to verifying; plain update, no event
	// StackCard records the card key's branch as stacked on base's (nil clears it); an agent must
	// hold key. base must be another task or bug of the same repository that is not closed, and the
	// stack must not loop. While base is not merged the merge check waits on key.
	StackCard(ctx context.Context, key string, base *string, by core.Actor) (core.Card, error)
	// DependCard replaces the cards key waits on (empty clears them); an agent must hold key. Each
	// must be another task or bug of the same repository that is not closed, and no chain of
	// dependencies may loop. An initial or queued card is not dispatched (card_wait, PickCard)
	// until each has passed or merged.
	DependCard(ctx context.Context, key string, deps []string, by core.Actor) (core.Card, error)
	MergeDue(ctx context.Context, repo string) (due []core.Card, open []string, err error)
	MergeReport(ctx context.Context, repo string, landed, checked []string, by core.Actor) (core.MergeResult, error)
	// MergeDue's due cards are the passed verifying cards whose next check is due and the cards
	// blocked on a rules change (BlockRulesChange), which are due on every check.
	// MergeCheck is MergeReport for the server's scan: a landed card merges only while it is a passed
	// verifying card, or one blocked on a rules change, whose verify base is still the Base it was
	// scanned from; otherwise it is skipped. A card blocked on a rules change never counts a check.
	MergeCheck(ctx context.Context, repo string, scan core.MergeScan, by core.Actor) (core.MergeResult, error)
	// IssueSyncDue returns, oldest first and at most limit, the cards linked to a GitHub issue
	// that have events past their sync cursor and whose next attempt is due.
	IssueSyncDue(ctx context.Context, limit int) ([]core.IssueSync, error)
	// IssueSynced moves key's sync cursor forward to seq (never back) and clears a recorded
	// failure; cleared reports whether there was one.
	IssueSynced(ctx context.Context, key string, seq int64) (cleared bool, err error)
	// IssueSyncFailed records a failed sync of key with msg, counts the attempt and makes the
	// next one due at next.
	IssueSyncFailed(ctx context.Context, key, msg string, next time.Time) error
	// CreateRunReport files an agent's run report on repo (NotFound when it does not exist),
	// keeping only the newest MaxRunReports of the repository.
	CreateRunReport(ctx context.Context, in core.NewRunReport, by core.Actor) (core.RunReport, error)
	// ListRunReports returns repo's newest run reports first, at most limit (1..MaxRunReports).
	ListRunReports(ctx context.Context, repo string, limit int) ([]core.RunReport, error)
	// SignIn upserts the account with its new token and opens a session for ttl; it returns the cookie value.
	SignIn(ctx context.Context, a core.GitHubAccount, ttl time.Duration) (string, error)
	Session(ctx context.Context, cookie string) (core.Session, error) // NotFound when missing or expired
	SessionToken(ctx context.Context, cookie string) (string, error)  // the session account's token; NotFound as Session
	// AccountGrant is the stored token of the GitHub account login with its refresh token and
	// expiries; NotFound when there is no such account.
	AccountGrant(ctx context.Context, login string) (core.AccountGrant, error)
	// SetAccountGrant replaces login's grant with g when its stored refresh token is still
	// prevRefresh; renewed is false, and nothing changes, when another renewal or a sign-in
	// came first. NotFound when there is no such account.
	SetAccountGrant(ctx context.Context, login, prevRefresh string, g core.AccountGrant) (renewed bool, err error)
	// OwnerLogin is the login and user id of the newest session admitted under ownerEmail
	// (case-insensitive); "" and 0 when none.
	OwnerLogin(ctx context.Context, ownerEmail string) (string, int64, error)
	// SignOut ends the session; forgetToken also deletes the account, its sessions and its repo links. Idempotent.
	SignOut(ctx context.Context, cookie string, forgetToken bool) error
	// Ready reports whether the database answers and its schema is the one this binary embeds.
	// ListWorkspaces returns the default workspace first, then those user (a GitHub user id) is
	// a member of, by creation.
	ListWorkspaces(ctx context.Context, user int64) ([]core.Workspace, error)
	CreateWorkspace(ctx context.Context, in core.NewWorkspace) (core.Workspace, error)
	// DeleteWorkspace removes workspace slug with every repo in it and their data, in one tx;
	// only an owner of it (user) who confirms the slug may.
	DeleteWorkspace(ctx context.Context, slug, confirm string, user int64) error
	// MultiWorkspace reports whether the store can hold more than the default workspace.
	MultiWorkspace() bool
	// MemberOf counts the workspaces user is a member of; a row kept from before user ids
	// counts for login.
	MemberOf(ctx context.Context, user int64, login string) (int, error)
	// ListMembers returns workspace's members, owners first, then by login.
	ListMembers(ctx context.Context, workspace int64) ([]core.Member, error)
	// AddMember adds m to workspace as the caller of role by: Forbidden unless by is owner or
	// admin, or when an admin adds an owner; Conflict when m.UserID is already a member.
	AddMember(ctx context.Context, workspace int64, by string, m core.Member) (core.Member, error)
	// SetMemberRole changes user's role in workspace: NotFound when not a member, Forbidden as
	// AddMember and when an admin changes an owner, Conflict when it demotes the last owner.
	SetMemberRole(ctx context.Context, workspace int64, by string, user int64, role string) (core.Member, error)
	// RemoveMember removes user from workspace and revokes their agent tokens in it, with the
	// errors of SetMemberRole.
	RemoveMember(ctx context.Context, workspace int64, by string, user int64) error
	// ListGrants returns workspace's repo grants by subject kind, subject and repo.
	ListGrants(ctx context.Context, workspace int64) ([]core.Grant, error)
	// SetGrant gives g.Subject g.Access to g.Repo, replacing an earlier grant of that repo:
	// Invalid for a bad kind, subject or access, NotFound when the member or the repo is not
	// in workspace.
	SetGrant(ctx context.Context, workspace int64, g core.Grant) (core.Grant, error)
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
	CreateAgentToken(ctx context.Context, workspace int64, in core.NewAgentToken) (core.AgentToken, string, error)
	// ListAgentTokens returns user's agent tokens in workspace, newest first, expired ones too.
	ListAgentTokens(ctx context.Context, workspace, user int64) ([]core.AgentToken, error)
	// RevokeAgentToken deletes user's agent token id in workspace; NotFound when it is not theirs.
	RevokeAgentToken(ctx context.Context, workspace, user, id int64) error
	// AgentTokenAuth returns the live agent token of value with its member's current role, and
	// records its use; NotFound when it is unknown, expired, revoked or its member is gone.
	AgentTokenAuth(ctx context.Context, value string) (core.TokenAuth, error)
	// EnsureOwner makes user (login) an owner of workspace, adding them when missing.
	EnsureOwner(ctx context.Context, workspace, user int64, login string) error
	// CheckGitHost fails with Invalid when a repo in workspace slug ("" = default) may not use
	// host, and with NotFound when there is no such workspace; see WithGitHosts.
	CheckGitHost(ctx context.Context, workspace, host string) error
	WorkspaceID(ctx context.Context, slug string) (int64, error) // NotFound when missing; "" = default
	// SetPlan defines plan p.Name or changes its limits: Invalid for a bad name or limit,
	// Conflict for a built-in plan (PlanFree, PlanUnlimited).
	SetPlan(ctx context.Context, p core.Plan) (core.Plan, error)
	// AssignPlan puts workspace slug ("" = default) on plan; NotFound when either is missing.
	AssignPlan(ctx context.Context, slug, plan string) (core.WorkspacePlan, error)
	// WorkspacePlan is workspace's plan with its usage and state; NotFound when it is missing.
	WorkspacePlan(ctx context.Context, workspace int64) (core.WorkspacePlan, error)
	// LinkInstallation links GitHub App installation in.ID, on account in.Account, to workspace,
	// replacing the one it had: Invalid for a bad id or account, Conflict when another workspace
	// has linked it.
	LinkInstallation(ctx context.Context, workspace int64, in core.Installation) (core.Installation, error)
	// WorkspaceInstallation is the installation linked to workspace; NotFound when none.
	WorkspaceInstallation(ctx context.Context, workspace int64) (core.Installation, error)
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
	SettleWorkspaces(ctx context.Context) ([]core.WorkspacePlan, error)
	// ListAudit returns workspace's audit log (0 = the server-wide rows), newest first, the rows
	// before seq before (0 = from the newest), at most limit (DefaultAuditPage when 0 or less,
	// MaxAuditPage at most). The rows are written by each change's own transaction, as the actor
	// AuditAs put in its ctx, and stay until their workspace is deleted.
	ListAudit(ctx context.Context, workspace, before int64, limit int) (core.AuditPage, error)
	// ExportWorkspace returns workspace's board file (its repositories, cards and rules, without
	// tokens, sessions, members, grants or installations) and records the export in its audit
	// log. NotFound when ctx is scoped to another workspace.
	ExportWorkspace(ctx context.Context, workspace int64) (core.BoardFile, error)
	// ImportWorkspace reads a board file from r into workspace, whatever workspace the file
	// names, within its plan; a hash another workspace holds is refused, and one workspace
	// already holds only with core.OnConflictReplace and Confirm naming its slug. A dry run answers
	// the preview and writes nothing; every other import, refused or not, is in its audit log.
	// A failure to read r wraps the reader's error. NotFound when ctx is scoped to another workspace.
	ImportWorkspace(ctx context.Context, workspace int64, r io.Reader, opt core.WorkspaceImport) (core.ImportPreview, error)
	Ready(ctx context.Context) error
	Close() error
}
