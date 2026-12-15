// The grants of a workspace, and the gate that holds a route to the caller's access to its repository.

package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// repoAccess gates a route that names a repository by :hash, or a card by :key (after
// resolveKey), on the caller's role and grants in the request's workspace. Owners and admins
// pass. A member or viewer without a grant of the repository gets not_found, as for one that
// does not exist; with only read access, or as a viewer, a write gets forbidden. An agent token
// is held to what both it and its member reach, and a read token to reads. The grants are read
// on every request, so one taken back is gone from the next.
func (a *api) repoAccess(n auth.Need) gin.HandlerFunc {
	return func(c *gin.Context) {
		role, t := c.GetString(roleKey), a.caller(c).Token
		if !auth.NeedsGrant(role) && t == nil {
			return
		}
		hash, what := c.Param("hash"), "repository "+c.Param("hash")
		if hash == "" {
			key := c.Param("key")
			var ok bool
			if hash, ok = core.KeyRepo(key); !ok {
				// not a card key: no repository to check a grant on, so it is missing
				a.fail(c, &core.Error{Code: core.NotFound, Message: "card " + key + " not found"})
				return
			}
			what = "card " + key
		}
		ctx := c.Request.Context()
		var may auth.Need
		var reach bool
		var err error
		if t != nil {
			may, reach, err = auth.TokenRepoAccess(ctx, a.st, t, role, hash)
		} else {
			may, reach, err = a.memberRepoAccess(ctx, a.caller(c).ID, role, hash)
		}
		switch {
		case err != nil:
			a.fail(c, err)
		case n == auth.NeedManage && may < auth.NeedManage:
			a.fail(c, &core.Error{Code: core.Forbidden, Message: "only an owner or admin of this workspace can change a repository's setup"})
		case !reach:
			a.fail(c, &core.Error{Code: core.NotFound, Message: what + " not found"})
		case n == auth.NeedWrite && may < auth.NeedWrite:
			a.fail(c, &core.Error{Code: core.Forbidden, Message: "read-only access to repository " + hash})
		}
	}
}

// memberRepoAccess is what a member or viewer (user, of role) may do to repo hash: auth.NeedRead or
// auth.NeedWrite, or reach false without a grant of it.
func (a *api) memberRepoAccess(ctx context.Context, user int64, role, hash string) (auth.Need, bool, error) {
	ws, _ := store.WorkspaceOf(ctx)
	access, err := a.st.RepoAccess(ctx, ws, core.GrantMember, strconv.FormatInt(user, 10), hash)
	if err != nil || access == "" {
		return auth.NeedRead, false, err
	}
	if role == core.RoleViewer || access != core.AccessWrite {
		return auth.NeedRead, true, nil
	}
	return auth.NeedWrite, true, nil
}

func (a *api) listGrants(c *gin.Context) {
	ws, _, ok := a.managedWorkspace(c, "grants")
	if !ok {
		return
	}
	list, err := a.st.ListGrants(c.Request.Context(), ws)
	respond(a, c, http.StatusOK, list, err)
}

// grantBody is a grant as a request names it; subjectKind defaults to member.
type grantBody struct {
	SubjectKind string `json:"subjectKind"`
	Subject     string `json:"subject"`
	Repo        string `json:"repo"`
	Access      string `json:"access"`
}

func (g grantBody) kind() string {
	if g.SubjectKind == "" {
		return core.GrantMember
	}
	return g.SubjectKind
}

// setGrant gives {"subject", "repo", "access", "subjectKind"?} the access, replacing the
// subject's earlier grant of that repo.
func (a *api) setGrant(c *gin.Context) {
	ws, _, ok := a.managedWorkspace(c, "grants")
	if !ok {
		return
	}
	var in grantBody
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	g, err := a.st.SetGrant(c.Request.Context(), ws, core.Grant{SubjectKind: in.kind(), Subject: in.Subject, Repo: in.Repo, Access: in.Access})
	respond(a, c, http.StatusOK, g, err)
}

// removeGrant takes back the grant named by {"subject", "repo", "subjectKind"?}, or the same as
// ?subject=&repo=&subjectKind=.
func (a *api) removeGrant(c *gin.Context) {
	ws, _, ok := a.managedWorkspace(c, "grants")
	if !ok {
		return
	}
	in := grantBody{SubjectKind: c.Query("subjectKind"), Subject: c.Query("subject"), Repo: c.Query("repo")}
	if c.Request.ContentLength != 0 {
		in = grantBody{}
		if err := reqctx.Bind(c, &in); err != nil {
			a.fail(c, err)
			return
		}
		if in.Access != "" {
			a.fail(c, reqctx.Invalid("unknown field access"))
			return
		}
	}
	if err := a.st.RemoveGrant(c.Request.Context(), ws, in.kind(), in.Subject, in.Repo); err != nil {
		a.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
