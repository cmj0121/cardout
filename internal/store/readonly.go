package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// States of a workspace against its plan. A workspace holding more than its plan allows (put
// on a smaller plan, say) moves from StateOK to StateGrace, where everything still works, for
// the grace period (WithGraceDays); still over at its end, it turns StateReadOnly. Back within
// its plan, from either, it is StateOK again at once.
//
// While a workspace is read only, every write scoped to it answers ReadOnly from the store's
// single write entry point, write. These still go through:
//   - writes whose ctx carries AllowReadOnly: the server's merge check, which still marks cards
//     merged, whatever starts it (its schedule, a webhook, a repository refresh), and the issue
//     sync, which mirrors those events to GitHub;
//   - the store methods that use writeAlways: DeleteRepo, RemoveMember, RevokeAgentToken and
//     DeleteWorkspace, which only take away and are how an owner or admin gets back within the
//     plan, the admins' SetPlan and AssignPlan, AgentTokenAuth's note of when a token was
//     last used, which a read-only workspace's tokens still need to sign in, and
//     ExportWorkspace's audit row, so a read-only workspace can still move out, and the audit
//     row of an import ImportWorkspace refused, which read only refuses too.
//
// An unscoped ctx (the CLI, migrations, the background jobs) is never refused.
const (
	StateOK       = "ok"
	StateGrace    = "grace"
	StateReadOnly = "read_only"
)

// DefaultGraceDays is the grace period without WithGraceDays.
const DefaultGraceDays = 14

// allowReadOnlyKey marks, in a context, writes a read-only workspace still takes.
type allowReadOnlyKey struct{}

// AllowReadOnly lets ctx's writes through while their workspace is read only. Only the
// server's own jobs that keep a read-only board current use it: the merge check (and the
// webhooks that start it) and the issue sync.
func AllowReadOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, allowReadOnlyKey{}, true)
}

func readOnlyAllowed(ctx context.Context) bool {
	ok, _ := ctx.Value(allowReadOnlyKey{}).(bool)
	return ok
}

// notReadOnly fails with ReadOnly when ctx is scoped to a read-only workspace, or workspace (0
// for none) is read only, and ctx does not carry AllowReadOnly.
func (s *SQL) notReadOnly(ctx context.Context, tx *sql.Tx, workspace int64) error {
	if readOnlyAllowed(ctx) {
		return nil
	}
	if id, ok := WorkspaceOf(ctx); ok {
		if err := s.readOnly(ctx, tx, id); err != nil {
			return err
		}
	}
	if workspace == 0 {
		return nil
	}
	return s.readOnly(ctx, tx, workspace)
}

// readOnly fails with ReadOnly when workspace id is read only.
func (s *SQL) readOnly(ctx context.Context, tx *sql.Tx, id int64) error {
	var slug, state string
	err := tx.QueryRowContext(ctx, s.q("SELECT slug, state FROM workspaces WHERE id = ?"), id).Scan(&slug, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // the write's own lookups answer for a missing workspace
	}
	if err != nil {
		return err
	}
	if state == StateReadOnly {
		return fail(ReadOnly, "workspace %s is read only: it is over its plan past its grace period; "+
			"an owner or admin may remove repositories or members, or a CardOut admin may change its plan", slug)
	}
	return nil
}

// overPlan reports whether usage passes any of plan's limits.
func overPlan(p Plan, u Usage) bool {
	past := func(max *int, have int) bool { return max != nil && have > *max }
	return past(p.MaxRepos, u.Repos) || past(p.MaxMembers, u.Members) || past(p.MaxCards, u.Cards)
}

// settle moves workspace to the state its usage and plan call for now, and reports whether it
// changed.
func (s *SQL) settle(ctx context.Context, tx *sql.Tx, workspace int64) (bool, error) {
	var state string
	var until sql.NullString
	err := tx.QueryRowContext(ctx, s.q("SELECT state, grace_until FROM workspaces WHERE id = ?"), workspace).Scan(&state, &until)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	p, err := s.workspacePlan(ctx, tx, workspace)
	if err != nil {
		return false, err
	}
	u, err := s.usage(ctx, tx, workspace)
	if err != nil {
		return false, err
	}
	now := s.now().UTC()
	next, nextUntil := state, until
	switch {
	case !overPlan(p, u):
		next, nextUntil = StateOK, sql.NullString{}
	case state == StateReadOnly:
	case state == StateGrace && until.Valid:
		if end, err := time.Parse(timeLayout, until.String); err != nil || !now.Before(end) {
			next = StateReadOnly
		}
	case s.grace <= 0:
		next, nextUntil = StateReadOnly, sql.NullString{}
	default:
		next = StateGrace
		nextUntil = sql.NullString{String: now.Add(s.grace).Format(timeLayout), Valid: true}
	}
	if next == state && nextUntil == until {
		return false, nil
	}
	if _, err = tx.ExecContext(ctx, s.q("UPDATE workspaces SET state = ?, grace_until = ? WHERE id = ?"), next, nextUntil, workspace); err != nil {
		return false, err
	}
	detail := map[string]any{"from": state, "to": next, "usage": u}
	if nextUntil.Valid {
		detail["graceUntil"] = nextUntil.String
	}
	return true, s.audit(ctx, tx, workspace, AuditWorkspaceState, detail)
}

// settleAll settles every workspace on plan.
func (s *SQL) settleAll(ctx context.Context, tx *sql.Tx, plan string) error {
	ids, err := s.workspaceIDs(ctx, tx, plan)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.settle(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// workspaceIDs lists the workspaces on plan, or every one for "".
func (s *SQL) workspaceIDs(ctx context.Context, q querier, plan string) ([]int64, error) {
	rows, err := q.QueryContext(ctx, s.q("SELECT id FROM workspaces WHERE ? = '' OR plan = ? ORDER BY id"), plan, plan)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *SQL) SettleWorkspaces(ctx context.Context) ([]WorkspacePlan, error) {
	ids, err := s.workspaceIDs(ctx, s.db, "")
	if err != nil {
		return nil, err
	}
	out := []WorkspacePlan{}
	for _, id := range ids {
		var changed bool
		err := s.writeAlways(ctx, workspacesLock, func(tx *sql.Tx) error {
			var err error
			changed, err = s.settle(ctx, tx, id)
			return err
		})
		if err != nil {
			return out, err
		}
		if !changed {
			continue
		}
		wp, err := s.WorkspacePlan(ctx, id)
		if err != nil {
			return out, err
		}
		out = append(out, wp)
	}
	return out, nil
}
