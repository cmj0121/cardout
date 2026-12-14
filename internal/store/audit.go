package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/cmj0121/cardout/internal/core"
)

// auditKey carries, in a context, who the audit log records as making its changes.
type auditKey struct{}

// AuditAs records a as the actor of the audit rows ctx's changes write.
func AuditAs(ctx context.Context, a core.Actor) context.Context {
	a.Token = ""
	return context.WithValue(ctx, auditKey{}, a)
}

// systemActor is the audit actor of changes no one requested: start-up and background jobs.
var systemActor = core.Actor{Kind: "system", Name: "cardout"}

// auditActor is the actor AuditAs recorded in ctx, with the member of an agent token when ctx
// has one, else the server itself.
func auditActor(ctx context.Context) core.Actor {
	a, ok := ctx.Value(auditKey{}).(core.Actor)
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
func (s *SQL) auditBy(ctx context.Context, tx *sql.Tx, workspace int64, by core.Actor, action string, detail any) error {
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
func (s *SQL) ListAudit(ctx context.Context, workspace, before int64, limit int) (core.AuditPage, error) {
	if limit <= 0 {
		limit = core.DefaultAuditPage
	}
	limit = min(limit, core.MaxAuditPage)
	out := core.AuditPage{Entries: []core.AuditEntry{}}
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
			var e core.AuditEntry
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
		return core.AuditPage{}, err
	}
	if len(out.Entries) > limit {
		out.Entries = out.Entries[:limit]
		next := out.Entries[limit-1].Seq
		out.Next = &next
	}
	return out, nil
}
