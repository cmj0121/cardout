// The audit log: its actions, entries and pages.

package core

import "encoding/json"

// Audit actions: what changed. Each row's detail names what it changed on, never a token value.
const (
	AuditWorkspaceCreate  = "workspace.create"
	AuditWorkspaceDelete  = "workspace.delete" // server-wide: the workspace's own rows go with it
	AuditMemberAdd        = "member.add"
	AuditMemberRole       = "member.role"
	AuditMemberRemove     = "member.remove"
	AuditGrantSet         = "grant.set"
	AuditGrantRemove      = "grant.remove"
	AuditTokenCreate      = "token.create"
	AuditTokenRevoke      = "token.revoke"
	AuditInstallationLink = "installation.link"
	AuditPlanSet          = "plan.set"        // server-wide
	AuditPlanAssign       = "plan.assign"     // in the workspace's log and server-wide
	AuditWorkspaceState   = "workspace.state" // over or back within its plan: ok, grace, read_only
	AuditDataKeyCreate    = "datakey.create"
	AuditDataKeyRewrap    = "datakey.rewrap"
	AuditDataKeyReplace   = "datakey.replace"
	AuditDataKeyReseal    = "datakey.reseal" // a repository token moved onto its workspace's data key
	AuditRulesChange      = "rules.change"
	AuditRepoVisibility   = "repo.visibility"
	AuditRepoCreate       = "repo.create"
	AuditRepoUpdate       = "repo.update" // the names of the fields it changed, never their values
	AuditRepoDelete       = "repo.delete"
	AuditRepoApprove      = "repo.approve"     // a CardOut admin's decision, in the workspace's log and server-wide
	AuditRepoReject       = "repo.reject"      // as AuditRepoApprove
	AuditWorkspaceExport  = "workspace.export" // how many repositories and cards the file held
	AuditWorkspaceImport  = "workspace.import" // imported or refused (with why), and how many repositories and cards
	AuditUserDeactivate   = "user.deactivate"  // server-wide, as the other user actions
	AuditUserReactivate   = "user.reactivate"
	AuditUserSignOut      = "user.signout" // how many sessions it ended
	AuditAlertsTest       = "alerts.test"  // server-wide: each channel's result, never its settings
)

// Audit page sizes.
const (
	DefaultAuditPage = 50
	MaxAuditPage     = 200
)

// AuditEntry is one audit log row.
type AuditEntry struct {
	Seq    int64           `json:"seq"`
	At     string          `json:"at"`
	Actor  Actor           `json:"actor"`
	Action string          `json:"action"`
	Detail json.RawMessage `json:"detail"`
}

// AuditPage is a page of the audit log, newest first; Next is the Before of the next page, nil
// on the last.
type AuditPage struct {
	Entries []AuditEntry `json:"entries"`
	Next    *int64       `json:"next"`
}
