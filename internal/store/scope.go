package store

import (
	"context"
	"database/sql"
	"strconv"
)

// scopeKey carries, in a context, the workspace a request may see.
type scopeKey struct{}

// InWorkspace scopes ctx to workspace id: the store then sees only that workspace's repos, cards,
// activity, rules, rules log and run reports, and anything else answers NotFound. On PostgreSQL
// every transaction also sets app.workspace_id, so the row-level security policies hide the other
// workspaces' rows even from a query that forgets to filter. A context without a scope sees every
// workspace: the background jobs, the CLI and migrations run that way.
func InWorkspace(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, scopeKey{}, id)
}

// WorkspaceOf returns the workspace ctx is scoped to; ok is false for an unscoped context.
func WorkspaceOf(ctx context.Context) (id int64, ok bool) {
	id, ok = ctx.Value(scopeKey{}).(int64)
	return id, ok
}

// repoScope is a condition on the repos column col (r.workspace_id) keeping a scoped context
// within its workspace; "" when unscoped. The id is an integer, so it is written inline.
func repoScope(ctx context.Context, col string) string {
	id, ok := WorkspaceOf(ctx)
	if !ok {
		return ""
	}
	return " AND " + col + " = " + strconv.FormatInt(id, 10)
}

// hashScope is a condition on the repo hash column col keeping a scoped context within its
// workspace; "" when unscoped.
func hashScope(ctx context.Context, col string) string {
	id, ok := WorkspaceOf(ctx)
	if !ok {
		return ""
	}
	return " AND " + col + " IN (SELECT hash FROM repos WHERE workspace_id = " + strconv.FormatInt(id, 10) + ")"
}

// scope sets, on PostgreSQL for a scoped ctx, app.workspace_id for tx alone, which the
// row-level security policies read.
func (s *SQL) scope(ctx context.Context, tx *sql.Tx) error {
	id, ok := WorkspaceOf(ctx)
	if !ok || s.d.name() != "postgres" {
		return nil
	}
	_, err := tx.ExecContext(ctx, "SELECT set_config('app.workspace_id', $1, true)", strconv.FormatInt(id, 10))
	return err
}

// RowSecurity reports whether PostgreSQL enforces the row-level security policies on this
// connection: a superuser or a role with BYPASSRLS skips them, leaving only the store's own
// workspace filters. SQLite has no row-level security and only the default workspace.
func (s *SQL) RowSecurity(ctx context.Context) (bool, error) {
	if s.d.name() != "postgres" {
		return false, nil
	}
	var bypass bool
	err := s.db.QueryRowContext(ctx, "SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user").Scan(&bypass)
	return !bypass, err
}
