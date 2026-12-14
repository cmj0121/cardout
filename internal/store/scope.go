// The scope of a request, carried in its context: the workspace it may see and the grantees that limit it.

package store

import (
	"context"

	"github.com/cmj0121/cardout/internal/core"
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

// Unscoped drops ctx's workspace scope, for a store method that must see a row another
// workspace holds; every statement it then runs names its workspace itself.
func Unscoped(ctx context.Context) context.Context {
	return context.WithValue(ctx, scopeKey{}, nil)
}

// granteeKey carries, in a context, the member or token whose repo grants limit what it sees.
type granteeKey struct{}

// AsGrantee limits ctx, scoped to a workspace, to the repositories granted to kind (GrantMember
// or GrantToken) subject: the others answer as missing, from every list and count too. Owners and
// admins see every repository, so their requests carry no member grantee. Each call adds to the
// grantees ctx already has, and a repository must be granted to all of them: an agent token sees
// what is granted both to it and to its member.
func AsGrantee(ctx context.Context, kind, subject string) context.Context {
	prev := Grantees(ctx)
	next := make([]core.Grantee, len(prev), len(prev)+1)
	copy(next, prev)
	return context.WithValue(ctx, granteeKey{}, append(next, core.Grantee{Kind: kind, Subject: subject}))
}

// GranteeOf returns the first grantee ctx is limited to; ok is false when it sees every repository.
func GranteeOf(ctx context.Context) (g core.Grantee, ok bool) {
	if list := Grantees(ctx); len(list) > 0 {
		return list[0], true
	}
	return core.Grantee{}, false
}

// Grantees returns every grantee ctx is limited to, in the order AsGrantee added them.
func Grantees(ctx context.Context) []core.Grantee {
	list, _ := ctx.Value(granteeKey{}).([]core.Grantee)
	return list
}
