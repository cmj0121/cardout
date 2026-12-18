// What a CardOut admin reads of the whole server, and decides on its repositories.

package store

import (
	"context"

	"github.com/cmj0121/cardout/internal/core"
)

// Admin is the server-wide reads of the CardOut admins, and their reviews of repositories. Every
// method sees the whole server, whatever workspace ctx is scoped to; who may call it is the
// caller's check. A list answers the page q picks and how many rows its filters keep in all.
type Admin interface {
	// AdminOverview counts the server's users, workspaces, repositories, cards, sessions and agent tokens.
	AdminOverview(ctx context.Context) (core.AdminOverview, error)
	// AdminUsers lists everyone who has signed in, by login, searching the login and the name. An
	// account from before user ids is one with UserID 0 until it signs in again.
	AdminUsers(ctx context.Context, q core.AdminQuery) ([]core.User, int, error)
	// AdminUser is user with their workspaces and the repositories borrowing their sign-in;
	// NotFound when they never signed in.
	AdminUser(ctx context.Context, user int64) (core.UserDetail, error)
	// AdminRepos lists the repositories of every workspace by name, searching the name and the URL.
	AdminRepos(ctx context.Context, q core.AdminQuery) ([]core.AdminRepo, int, error)
	// DecideRepo approves or rejects repo hash, whose URL must still be url, as by: Conflict when it
	// has another one or none, and for rejecting an approved repo. The state it already has is
	// answered with nothing written and changed false.
	DecideRepo(ctx context.Context, hash, url string, approve bool, by core.Actor) (r core.AdminRepo, changed bool, err error)
	// AdminWorkspaces lists the workspaces by slug, searching the slug and the name.
	AdminWorkspaces(ctx context.Context, q core.AdminQuery) ([]core.AdminWorkspace, int, error)
	// ListPlans returns every defined plan by name.
	ListPlans(ctx context.Context) ([]core.AdminPlan, error)
}
