// The workspaces a caller reaches, and their role in the one a request names.

package httpapi

import (
	"cmp"
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// roleKey carries, in a gin context, the caller's role in the request's workspace.
const roleKey = "cardout.role"

// inDefault scopes the request to the default workspace: the /api/v1/... routes, every agent
// token and MCP. In service mode the caller must be one of its members.
func (a *api) inDefault(c *gin.Context) { a.enter(c, "") }

// inWorkspace scopes the request to workspace :slug. One that does not exist, or that the caller
// is not a member of, answers not_found, as does every workspace but the default for an agent.
func (a *api) inWorkspace(c *gin.Context) { a.enter(c, auth.WorkspaceSlug(c.Param("slug"))) }

// enter scopes the request to workspace slug ("" = default) and records the caller's role in
// it, read again on every request, so a member removed or demoted is so from the next one.
func (a *api) enter(c *gin.Context, slug string) {
	ctx := c.Request.Context()
	role, err := a.role(ctx, c, slug)
	if err != nil {
		a.fail(c, err)
		return
	}
	id := core.DefaultWorkspace
	if slug != "" {
		if id, err = a.st.WorkspaceID(ctx, slug); err != nil {
			a.fail(c, err)
			return
		}
	}
	if a.service && reqctx.Cred(c) != "" && !a.limits.InWorkspace(c, id) {
		return
	}
	c.Set(roleKey, role)
	c.Request = c.Request.WithContext(a.limit(store.InWorkspace(ctx, id), c, role))
}

// limit returns ctx, scoped to a workspace, limited to the repositories granted to the caller
// when their role there needs grants (member, viewer); owners and admins see every repository.
// An agent token is limited to what both it and its member reach.
func (a *api) limit(ctx context.Context, c *gin.Context, role string) context.Context {
	if t := a.caller(c).Token; t != nil {
		return auth.TokenLimit(ctx, t, role)
	}
	if !auth.NeedsGrant(role) {
		return ctx
	}
	return store.AsGrantee(ctx, core.GrantMember, strconv.FormatInt(a.caller(c).ID, 10))
}

// role is the caller's role in workspace slug ("" = default); NotFound when they are not a
// member of it, or it does not exist. An agent token reaches its own workspace alone, with its
// member's role there as of the request.
func (a *api) role(ctx context.Context, c *gin.Context, slug string) (string, error) {
	if t := a.caller(c).Token; t != nil {
		id, err := a.st.WorkspaceID(ctx, slug)
		if err == nil && id != t.Workspace {
			err = &core.Error{Code: core.NotFound, Message: "workspace " + cmp.Or(slug, "default") + " not found"}
		}
		return t.Role, err
	}
	if slug == "" && !a.service {
		return core.RoleOwner, nil
	}
	list, err := a.workspaces(ctx, c)
	if err != nil {
		return "", err
	}
	want := slug
	if want == "" {
		want = "default"
	}
	for _, w := range list {
		if w.Slug == want {
			return w.Role, nil
		}
	}
	return "", &core.Error{Code: core.NotFound, Message: "workspace " + want + " not found"}
}

// routeSlug is the workspace the request's route names: "" for /api/v1/... and the default one.
func routeSlug(c *gin.Context) string {
	return auth.WorkspaceSlug(c.Param("slug"))
}

// caller is the person making the request: the one a gate authenticated, else, in local mode
// where the gate names only a browser's writes, the session cookie's; zero for none (local mode
// without sign-in, or an agent).
func (a *api) caller(c *gin.Context) reqctx.Caller {
	if who, ok := reqctx.CallerOf(c); ok {
		return who
	}
	if reqctx.Actor(c) != reqctx.LocalActor || a.au == nil {
		return reqctx.Caller{}
	}
	s, err := a.au.Current(c.Request)
	if err != nil {
		return reqctx.Caller{}
	}
	return a.au.Caller(s)
}

// workspaces lists the caller's workspaces with their role in each. Outside service mode
// everyone the server lets in owns the default one; in service mode its members do, and the
// owner always owns it. An agent token lists its own workspace alone.
func (a *api) workspaces(ctx context.Context, c *gin.Context) ([]core.Workspace, error) {
	who := a.caller(c)
	list, err := a.st.ListWorkspaces(ctx, who.ID)
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, w := range list {
		if w.Slug == "default" && (!a.service || who.Owner) {
			w.Role = core.RoleOwner
		}
		if w.Role == "" {
			continue
		}
		if who.Token != nil {
			if id, err := a.st.WorkspaceID(ctx, auth.WorkspaceSlug(w.Slug)); err != nil || id != who.Token.Workspace {
				continue
			}
		}
		out = append(out, w)
	}
	return out, nil
}

// manages fails unless the caller is an owner or admin of workspace slug ("" = default): NotFound
// when not a member, Forbidden for another role.
func (a *api) manages(ctx context.Context, c *gin.Context, slug string) error {
	role, err := a.role(ctx, c, slug)
	if err != nil {
		return err
	}
	if t := a.caller(c).Token; t != nil && (!t.AllRepos || t.Access != core.AccessWrite) {
		return &core.Error{Code: core.Forbidden, Message: "only an agent token with write access to every repository can register one"}
	}
	if role == core.RoleOwner || role == core.RoleAdmin {
		return nil
	}
	return &core.Error{Code: core.Forbidden, Message: "only an owner or admin of this workspace can register a repository"}
}

func (a *api) listWorkspaces(c *gin.Context) {
	list, err := a.workspaces(c.Request.Context(), c)
	respond(a, c, http.StatusOK, list, err)
}

// createWorkspace creates {"slug", "name"?} owned by the signed-in caller. A login CARDOUT_ADMINS
// lists creates one while the per-user limit is 0; the owner, when not listed, does not.
func (a *api) createWorkspace(c *gin.Context) {
	var in struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	}
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	who := a.caller(c)
	if who.Token != nil {
		a.fail(c, &core.Error{Code: core.Forbidden, Message: "an agent token cannot create a workspace"})
		return
	}
	w, err := a.st.CreateWorkspace(c.Request.Context(), core.NewWorkspace{
		Slug: in.Slug, Name: in.Name, OwnerID: who.ID, Owner: who.Login, Limit: a.perUser,
		Admin: a.admins.Lists() && a.admins.Is(who),
	})
	respond(a, c, http.StatusCreated, w, err)
}

// deleteWorkspace removes workspace :slug and all its data; the caller must be a person on the
// board who owns it and confirms the slug, as {"confirm": slug} or ?confirm=slug.
func (a *api) deleteWorkspace(c *gin.Context) {
	if !reqctx.BoardSession(c) {
		a.fail(c, &core.Error{Code: core.Forbidden, Message: "only a person on the board can delete a workspace"})
		return
	}
	confirm := c.Query("confirm")
	if c.Request.ContentLength != 0 {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := reqctx.Bind(c, &in); err != nil {
			a.fail(c, err)
			return
		}
		confirm = in.Confirm
	}
	if err := a.st.DeleteWorkspace(c.Request.Context(), c.Param("slug"), confirm, a.caller(c).ID); err != nil {
		a.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
