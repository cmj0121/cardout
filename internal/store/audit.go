package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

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
	AuditPlanSet          = "plan.set" // server-wide
	AuditPlanAssign       = "plan.assign"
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
	AuditWorkspaceExport  = "workspace.export" // how many repositories and cards the file held
	AuditWorkspaceImport  = "workspace.import" // imported or refused (with why), and how many repositories and cards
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

// auditKey carries, in a context, who the audit log records as making its changes.
type auditKey struct{}

// AuditAs records a as the actor of the audit rows ctx's changes write.
func AuditAs(ctx context.Context, a Actor) context.Context {
	a.Token = ""
	return context.WithValue(ctx, auditKey{}, a)
}

// systemActor is the audit actor of changes no one requested: start-up and background jobs.
var systemActor = Actor{Kind: "system", Name: "cardout"}

// auditActor is the actor AuditAs recorded in ctx, with the member of an agent token when ctx
// has one, else the server itself.
func auditActor(ctx context.Context) Actor {
	a, ok := ctx.Value(auditKey{}).(Actor)
	if !ok {
		a = systemActor
	}
	if a.Member == "" {
		a.Member = tokenMember(ctx)
	}
	return a
}

// audit writes one audit row for workspace (0 = server-wide) in tx, as auditActor(ctx).
func (s *SQL) audit(ctx context.Context, tx *sql.Tx, workspace int64, action string, detail any) error {
	return s.auditBy(ctx, tx, workspace, auditActor(ctx), action, detail)
}

// auditBy is audit with an explicit actor.
func (s *SQL) auditBy(ctx context.Context, tx *sql.Tx, workspace int64, by Actor, action string, detail any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	var ws any
	if workspace != 0 {
		ws = workspace
	}
	_, err = tx.ExecContext(ctx, s.q("INSERT INTO audit_log (workspace_id, at, actor_kind, actor, actor_member, action, detail) VALUES (?, ?, ?, ?, ?, ?, ?)"),
		ws, s.stamp(), by.Kind, by.Name, by.Member, action, string(raw))
	return err
}

// ListAudit returns workspace's audit log (0 = the server-wide rows), newest first, the rows
// before seq before (0 = from the newest), at most limit (DefaultAuditPage when 0 or less,
// MaxAuditPage at most).
func (s *SQL) ListAudit(ctx context.Context, workspace, before int64, limit int) (AuditPage, error) {
	if limit <= 0 {
		limit = DefaultAuditPage
	}
	limit = min(limit, MaxAuditPage)
	out := AuditPage{Entries: []AuditEntry{}}
	if scoped, ok := WorkspaceOf(ctx); ok && scoped != workspace {
		return out, nil
	}
	cond := "workspace_id = ?"
	args := []any{workspace}
	if workspace == 0 {
		cond, args = "workspace_id IS NULL", nil
	}
	if before > 0 {
		cond += " AND seq < ?"
		args = append(args, before)
	}
	args = append(args, limit+1)
	err := s.read(ctx, func(q querier) error {
		rows, err := q.QueryContext(ctx, s.q("SELECT seq, at, actor_kind, actor, actor_member, action, detail FROM audit_log WHERE "+cond+
			" ORDER BY seq DESC LIMIT ?"), args...)
		if err != nil {
			return err
		}
		defer closeQuietly(rows)
		for rows.Next() {
			var e AuditEntry
			var detail string
			if err := rows.Scan(&e.Seq, &e.At, &e.Actor.Kind, &e.Actor.Name, &e.Actor.Member, &e.Action, &detail); err != nil {
				return err
			}
			e.Detail = json.RawMessage(detail)
			out.Entries = append(out.Entries, e)
		}
		return rows.Err()
	})
	if err != nil {
		return AuditPage{}, err
	}
	if len(out.Entries) > limit {
		out.Entries = out.Entries[:limit]
		next := out.Entries[limit-1].Seq
		out.Next = &next
	}
	return out, nil
}
