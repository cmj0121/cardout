// Writing the audit log inside each change's own transaction, and reading it.

package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// audit writes one audit row for workspace (0 = server-wide) in tx, as store.AuditActor(ctx).
func (s *SQL) audit(ctx context.Context, tx *sql.Tx, workspace int64, action string, detail any) error {
	return s.auditBy(ctx, tx, workspace, store.AuditActor(ctx), action, detail)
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

// RecordAudit takes workspacesLock, the first in write's order, as the other server-wide rows'
// changes do (plans, workspace deletes); its one INSERT needs no lock of its own.
func (s *SQL) RecordAudit(ctx context.Context, action string, detail any) error {
	return s.write(ctx, workspacesLock, func(tx *sql.Tx) error {
		return s.audit(ctx, tx, 0, action, detail)
	})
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
	if scoped, ok := store.WorkspaceOf(ctx); ok && scoped != workspace {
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
