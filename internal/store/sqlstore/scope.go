// The SQL conditions and settings that keep a scoped context within its workspace and grants.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// grantScope is a condition on the repo hash column col keeping a grantee's context to the
// repositories granted to every one of its grantees; "" without one. A malformed grantee sees nothing.
func grantScope(ctx context.Context, col string) string {
	ws, _ := store.WorkspaceOf(ctx)
	var out strings.Builder
	for _, g := range store.Grantees(ctx) {
		if (g.Kind != core.GrantMember && g.Kind != core.GrantToken) || !core.ValidSubject(g.Subject) {
			return " AND FALSE"
		}
		out.WriteString(" AND " + col + " IN (SELECT repo FROM repo_grants WHERE workspace_id = " + strconv.FormatInt(ws, 10) +
			" AND subject_kind = '" + g.Kind + "' AND subject = '" + g.Subject + "')")
	}
	return out.String()
}

// repoScope is a condition on the repos table, as alias ("r." or ""), keeping a scoped context
// within its workspace and a grantee's to its granted repositories; "" when unscoped.
func repoScope(ctx context.Context, alias string) string {
	id, ok := store.WorkspaceOf(ctx)
	if !ok {
		return grantScope(ctx, alias+"hash")
	}
	return " AND " + alias + "workspace_id = " + strconv.FormatInt(id, 10) + grantScope(ctx, alias+"hash")
}

// hashScope is a condition on the repo hash column col keeping a scoped context within its
// workspace and a grantee's to its granted repositories; "" when unscoped.
func hashScope(ctx context.Context, col string) string {
	id, ok := store.WorkspaceOf(ctx)
	if !ok {
		return grantScope(ctx, col)
	}
	return " AND " + col + " IN (SELECT hash FROM repos WHERE workspace_id = " + strconv.FormatInt(id, 10) + ")" + grantScope(ctx, col)
}

// scope sets, on PostgreSQL for a scoped ctx, app.workspace_id for tx alone, which the
// row-level security policies read.
func (s *SQL) scope(ctx context.Context, tx *sql.Tx) error {
	id, ok := store.WorkspaceOf(ctx)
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
	err := s.db.QueryRowContext(ctx, bypassesRLSQuery).Scan(&bypass)
	return !bypass, err
}

// bypassesRLSQuery is true when the connection's role skips row-level security.
const bypassesRLSQuery = "SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user"

// probeTimeout bounds the whole of BypassesRLS; a test shortens it.
var probeTimeout = defaultConnectTimeout

// BypassesRLS reports whether the role cfg connects as skips PostgreSQL's row-level security: a
// superuser or a role with BYPASSRLS. It asks on a connection of its own, closed before it
// returns, within probeTimeout, and migrates nothing, so it can run before Open. SQLite has no row-level security
// to skip, so it is false there.
func BypassesRLS(ctx context.Context, cfg Config) (bool, error) {
	if cfg.Driver != "postgres" {
		return false, nil
	}
	pc, err := pgConfig(cfg.DSN)
	if err != nil {
		return false, errors.New("row-level security check: the PostgreSQL DSN does not parse") // pgx's error may quote the password
	}
	// One deadline for the connection, the question and the close: a server that accepts the
	// connection and then says nothing must not hold the start up.
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, pc)
	if err != nil {
		return false, fmt.Errorf("row-level security check: %w", err)
	}
	var bypass bool
	err = conn.QueryRow(ctx, bypassesRLSQuery).Scan(&bypass)
	// the answer is already read, or err says why not; a failed close adds nothing to either
	_ = conn.Close(ctx)
	if err != nil {
		return false, fmt.Errorf("row-level security check: read the role: %w", err)
	}
	return bypass, nil
}
