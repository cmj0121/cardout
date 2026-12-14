// What a role and an agent token reach in a workspace: the rule the API, MCP and the streams share.

package auth

import (
	"context"
	"strconv"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// Need is what a route needs of the repository it names.
type Need int

const (
	NeedRead   Need = iota // read it: a grant of either access
	NeedWrite              // change its cards: a write grant, and a role other than viewer
	NeedManage             // change its setup: an owner or admin
)

// WorkspaceSlug maps a request's workspace to the store's: "" for the default one.
func WorkspaceSlug(slug string) string {
	if slug == "default" {
		return ""
	}
	return slug
}

// NeedsGrant reports whether role reaches a repository only through a grant.
func NeedsGrant(role string) bool {
	return role != core.RoleOwner && role != core.RoleAdmin
}

// TokenLimit returns ctx, scoped to t's workspace, limited to what t reaches: the repositories
// granted to its member when their role needs grants, and to t itself unless it names every one.
func TokenLimit(ctx context.Context, t *core.TokenAuth, role string) context.Context {
	if NeedsGrant(role) {
		ctx = store.AsGrantee(ctx, core.GrantMember, strconv.FormatInt(t.UserID, 10))
	}
	if !t.AllRepos {
		ctx = store.AsGrantee(ctx, core.GrantToken, strconv.FormatInt(t.ID, 10))
	}
	return ctx
}

// TokenRepoAccess is what t may do to repo hash in its workspace, as its member's role allows
// now: NeedRead, NeedWrite, or ok false when it does not reach the repository. Owners and admins
// with an all-repos write token manage it too.
func TokenRepoAccess(ctx context.Context, st store.Grants, t *core.TokenAuth, role, hash string) (Need, bool, error) {
	write := t.Access == core.AccessWrite && role != core.RoleViewer
	if NeedsGrant(role) {
		access, err := st.RepoAccess(ctx, t.Workspace, core.GrantMember, strconv.FormatInt(t.UserID, 10), hash)
		if err != nil || access == "" {
			return NeedRead, false, err
		}
		write = write && access == core.AccessWrite
	}
	if !t.AllRepos {
		access, err := st.RepoAccess(ctx, t.Workspace, core.GrantToken, strconv.FormatInt(t.ID, 10), hash)
		if err != nil || access == "" {
			return NeedRead, false, err
		}
		write = write && access == core.AccessWrite
	}
	switch {
	case !write:
		return NeedRead, true, nil
	case NeedsGrant(role) || !t.AllRepos:
		return NeedWrite, true, nil
	}
	return NeedManage, true, nil
}
