// Who a request acts as, carried in its context: the audit log's actor and an agent token's member.

package store

import (
	"context"

	"github.com/cmj0121/cardout/internal/core"
)

// auditKey carries, in a context, who the audit log records as making its changes.
type auditKey struct{}

// AuditAs records a as the actor of the audit rows ctx's changes write.
func AuditAs(ctx context.Context, a core.Actor) context.Context {
	a.Token = ""
	return context.WithValue(ctx, auditKey{}, a)
}

// SystemActor is the audit actor of changes no one requested: start-up and background jobs.
var SystemActor = core.Actor{Kind: "system", Name: "cardout"}

// AuditActor is the actor AuditAs recorded in ctx, with the member of an agent token when ctx
// has one, else the server itself.
func AuditActor(ctx context.Context) core.Actor {
	a, ok := ctx.Value(auditKey{}).(core.Actor)
	if !ok {
		a = SystemActor
	}
	if a.Member == "" {
		a.Member = TokenMember(ctx)
	}
	return a
}

// tokenMemberKey carries, in a context, the login of the member whose agent token makes the request.
type tokenMemberKey struct{}

// ByTokenOf marks ctx as a request of an agent token of member login: the events it writes record
// the member beside the agent.
func ByTokenOf(ctx context.Context, login string) context.Context {
	return context.WithValue(ctx, tokenMemberKey{}, login)
}

// TokenMember is the member ByTokenOf recorded in ctx; "" for none.
func TokenMember(ctx context.Context) string {
	login, _ := ctx.Value(tokenMemberKey{}).(string)
	return login
}
