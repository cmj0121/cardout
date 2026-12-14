package store

import (
	"context"
	"database/sql"
	"regexp"
	"strconv"
	"strings"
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

// granteeKey carries, in a context, the member or token whose repo grants limit what it sees.
type granteeKey struct{}

// Grantee is who a grant is given to: a workspace member (Subject is their GitHub user id) or
// an agent token (Subject is its id).
type Grantee struct {
	Kind    string
	Subject string
}

// subjectPattern is what a grant's subject may hold; it is written into SQL inline.
var subjectPattern = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)

// validSubject reports whether subject may be a grant's subject.
func validSubject(subject string) bool { return subjectPattern.MatchString(subject) }

// AsGrantee limits ctx, scoped to a workspace, to the repositories granted to kind (GrantMember
// or GrantToken) subject: the others answer as missing, from every list and count too. Owners and
// admins see every repository, so their requests carry no member grantee. Each call adds to the
// grantees ctx already has, and a repository must be granted to all of them: an agent token sees
// what is granted both to it and to its member.
func AsGrantee(ctx context.Context, kind, subject string) context.Context {
	prev := grantees(ctx)
	next := make([]Grantee, len(prev), len(prev)+1)
	copy(next, prev)
	return context.WithValue(ctx, granteeKey{}, append(next, Grantee{Kind: kind, Subject: subject}))
}

// GranteeOf returns the first grantee ctx is limited to; ok is false when it sees every repository.
func GranteeOf(ctx context.Context) (g Grantee, ok bool) {
	if list := grantees(ctx); len(list) > 0 {
		return list[0], true
	}
	return Grantee{}, false
}

func grantees(ctx context.Context) []Grantee {
	list, _ := ctx.Value(granteeKey{}).([]Grantee)
	return list
}

// grantScope is a condition on the repo hash column col keeping a grantee's context to the
// repositories granted to every one of its grantees; "" without one. A malformed grantee sees nothing.
func grantScope(ctx context.Context, col string) string {
	ws, _ := WorkspaceOf(ctx)
	var out strings.Builder
	for _, g := range grantees(ctx) {
		if (g.Kind != GrantMember && g.Kind != GrantToken) || !validSubject(g.Subject) {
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
	id, ok := WorkspaceOf(ctx)
	if !ok {
		return grantScope(ctx, alias+"hash")
	}
	return " AND " + alias + "workspace_id = " + strconv.FormatInt(id, 10) + grantScope(ctx, alias+"hash")
}

// hashScope is a condition on the repo hash column col keeping a scoped context within its
// workspace and a grantee's to its granted repositories; "" when unscoped.
func hashScope(ctx context.Context, col string) string {
	id, ok := WorkspaceOf(ctx)
	if !ok {
		return grantScope(ctx, col)
	}
	return " AND " + col + " IN (SELECT hash FROM repos WHERE workspace_id = " + strconv.FormatInt(id, 10) + ")" + grantScope(ctx, col)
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
