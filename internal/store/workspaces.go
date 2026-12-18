// The workspaces that own repositories, and the members, grants, tokens, plan and logs of each.

package store

import (
	"context"
	"io"

	"github.com/cmj0121/cardout/internal/core"
)

// Workspaces is the tenants and which of them owns what.
type Workspaces interface {
	// ListWorkspaces returns the default workspace first, then those user (a GitHub user id) is
	// a member of, by creation.
	ListWorkspaces(ctx context.Context, user int64) ([]core.Workspace, error)
	CreateWorkspace(ctx context.Context, in core.NewWorkspace) (core.Workspace, error)
	// DeleteWorkspace removes workspace slug with every repo in it and their data, in one tx;
	// only an owner of it (user) who confirms the slug may.
	DeleteWorkspace(ctx context.Context, slug, confirm string, user int64) error
	// MultiWorkspace reports whether the store can hold more than the default workspace.
	MultiWorkspace() bool
	// WorkspaceID is the id of workspace slug ("" = default); NotFound when missing.
	WorkspaceID(ctx context.Context, slug string) (int64, error)
	// RepoWorkspace is the id of the workspace owning repo hash, whatever ctx is scoped to;
	// NotFound when there is no such repo.
	RepoWorkspace(ctx context.Context, hash string) (int64, error)
	// CheckGitHost fails with Invalid when a repo in workspace slug ("" = default) may not use
	// host, and with NotFound when there is no such workspace; see sqlstore.WithGitHosts.
	CheckGitHost(ctx context.Context, workspace, host string) error
}

// Members is who belongs to a workspace and in which role.
type Members interface {
	// MemberOf counts the workspaces user is a member of, by user id alone: a row without one
	// counts for nobody, whatever login it shows.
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
	// EnsureOwner makes user (login) an owner of workspace, adding them when missing.
	EnsureOwner(ctx context.Context, workspace, user int64, login string) error
}

// Grants is which repositories of a workspace a member or an agent token may reach.
type Grants interface {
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
}

// AgentTokens is the tokens a member gives agents to act in a workspace.
type AgentTokens interface {
	// CreateAgentToken gives member in.UserID of workspace a new agent token and returns it with
	// its value, which is not kept: Invalid for a bad name, access, lifetime or repos, NotFound
	// when the member is not in workspace or deactivated, or a repo is not one they may reach, Quota past
	// MaxMemberTokens.
	CreateAgentToken(ctx context.Context, workspace int64, in core.NewAgentToken) (core.AgentToken, string, error)
	// ListAgentTokens returns user's agent tokens in workspace, newest first, expired ones too.
	ListAgentTokens(ctx context.Context, workspace, user int64) ([]core.AgentToken, error)
	// RevokeAgentToken deletes user's agent token id in workspace; NotFound when it is not theirs.
	RevokeAgentToken(ctx context.Context, workspace, user, id int64) error
	// AgentTokenAuth returns the live agent token of value with its member's current role, and
	// records its use; NotFound when it is unknown, expired, revoked or its member is gone
	// or deactivated.
	AgentTokenAuth(ctx context.Context, value string) (core.TokenAuth, error)
}

// Plans is the limits a workspace lives within and the state its usage puts it in.
type Plans interface {
	// SetPlan defines plan p.Name or changes its limits: Invalid for a bad name or limit,
	// Conflict for a built-in plan (PlanFree, PlanUnlimited).
	SetPlan(ctx context.Context, p core.Plan) (core.Plan, error)
	// AssignPlan puts workspace slug ("" = default) on plan; NotFound when either is missing. Both
	// the workspace's audit log and the server-wide one record it.
	AssignPlan(ctx context.Context, slug, plan string) (core.WorkspacePlan, error)
	// WorkspacePlan is workspace's plan with its usage and state; NotFound when it is missing.
	WorkspacePlan(ctx context.Context, workspace int64) (core.WorkspacePlan, error)
	// SettleWorkspaces moves every workspace to the state its usage and plan call for now (see
	// StateGrace) and returns the ones whose state changed.
	SettleWorkspaces(ctx context.Context) ([]core.WorkspacePlan, error)
}

// Installations is the GitHub App installations linked to workspaces.
type Installations interface {
	// LinkInstallation links GitHub App installation in.ID, on account in.Account, to workspace,
	// replacing the one it had: Invalid for a bad id or account, Conflict when another workspace
	// has linked it.
	LinkInstallation(ctx context.Context, workspace int64, in core.Installation) (core.Installation, error)
	// WorkspaceInstallation is the installation linked to workspace; NotFound when none.
	WorkspaceInstallation(ctx context.Context, workspace int64) (core.Installation, error)
	// InstallationWorkspace is the id of the workspace installation id is linked to, whatever
	// ctx is scoped to; NotFound when none.
	InstallationWorkspace(ctx context.Context, id int64) (int64, error)
}

// Webhooks is the record of handled webhook deliveries, which keeps a replay from running twice.
type Webhooks interface {
	// WebhookDeliverySeen reports, recording nothing, whether webhook delivery id was recorded
	// within WebhookReplayWindow. Invalid for an empty or overlong id.
	WebhookDeliverySeen(ctx context.Context, id string) (seen bool, err error)
	// WebhookDelivery records webhook delivery id, once its event was handled, and reports whether
	// it is new: false when the same id was recorded within WebhookReplayWindow. Invalid for an
	// empty or overlong id.
	WebhookDelivery(ctx context.Context, id string) (fresh bool, err error)
}

// Audit is the log of who changed what in a workspace.
type Audit interface {
	// ListAudit returns workspace's audit log (0 = the server-wide rows), newest first, the rows
	// before seq before (0 = from the newest), at most limit (DefaultAuditPage when 0 or less,
	// MaxAuditPage at most). The rows are written by each change's own transaction, as the actor
	// AuditAs put in its ctx, and stay until their workspace is deleted.
	ListAudit(ctx context.Context, workspace, before int64, limit int) (core.AuditPage, error)
	// RecordAudit writes one server-wide row of action with detail, as the actor AuditAs put in
	// its ctx, for what changes nothing stored: an alert test. Detail never holds a secret.
	RecordAudit(ctx context.Context, action string, detail any) error
}

// BoardFiles moves a workspace's board out to a file and in from one.
type BoardFiles interface {
	// ExportWorkspace returns workspace's board file (its repositories, cards and rules, without
	// tokens, sessions, members, grants or installations) and records the export in its audit
	// log. NotFound when ctx is scoped to another workspace.
	ExportWorkspace(ctx context.Context, workspace int64) (core.BoardFile, error)
	// ImportWorkspace reads a board file from r into workspace, whatever workspace the file
	// names, within its plan; a hash another workspace holds is refused, and one workspace
	// already holds only with OnConflictReplace and Confirm naming its slug. The file's review
	// states are ignored: opt.Pending and the URL already stored decide. A dry run answers
	// the preview and writes nothing; every other import, refused or not, is in its audit log.
	// A failure to read r wraps the reader's error. NotFound when ctx is scoped to another workspace.
	ImportWorkspace(ctx context.Context, workspace int64, r io.Reader, opt core.WorkspaceImport) (core.ImportPreview, error)
}
