package server

import (
	"context"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/store"
)

// DefaultWorkspacesPerUser is how many workspaces one login may own when WithWorkspaces is not given.
const DefaultWorkspacesPerUser = 3

// WithWorkspaces sets how many workspaces one login may own; 0 turns creating them off.
func WithWorkspaces(perUser int) Option {
	return func(o *options) { o.workspaces = max(perUser, 0) }
}

// workspaceSlug maps a request's workspace to the store's: "" for the default one.
func workspaceSlug(slug string) string {
	if slug == "default" {
		return ""
	}
	return slug
}

// inDefault scopes the request to the default workspace: the /api/v1/... routes, every agent
// token and MCP.
func (a *api) inDefault(c *gin.Context) {
	c.Request = c.Request.WithContext(store.InWorkspace(c.Request.Context(), store.DefaultWorkspace))
}

// inWorkspace scopes the request to workspace :slug. One that does not exist, or that the caller
// is not a member of, answers not_found, as does every workspace but the default for an agent.
func (a *api) inWorkspace(c *gin.Context) {
	ctx := c.Request.Context()
	slug := workspaceSlug(c.Param("slug"))
	if slug != "" {
		list, err := a.workspaces(ctx, c)
		if err != nil {
			a.fail(c, err)
			return
		}
		if !slices.ContainsFunc(list, func(w store.Workspace) bool { return w.Slug == slug }) {
			a.fail(c, &store.Error{Code: store.NotFound, Message: "workspace " + slug + " not found"})
			return
		}
	}
	id, err := a.st.WorkspaceID(ctx, slug)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.Request = c.Request.WithContext(store.InWorkspace(ctx, id))
}

// routeSlug is the workspace the request's route names: "" for /api/v1/... and the default one.
func routeSlug(c *gin.Context) string {
	return workspaceSlug(c.Param("slug"))
}

// callerLogin is the GitHub login of the request's person, or "" for none (local mode without
// sign-in, or an agent). In local mode the auth gate names only a browser's writes, so a read
// falls back to the session cookie.
func (a *api) callerLogin(c *gin.Context) string {
	who := actor(c)
	if who.Kind != "human" {
		return ""
	}
	if who != localActor {
		return who.Name
	}
	if a.au == nil {
		return ""
	}
	s, err := a.au.current(c.Request)
	if err != nil {
		return ""
	}
	return s.Login
}

// workspaces lists the caller's workspaces. Everyone the gate lets in owns the default one until
// its members are kept.
func (a *api) workspaces(ctx context.Context, c *gin.Context) ([]store.Workspace, error) {
	list, err := a.st.ListWorkspaces(ctx, a.callerLogin(c))
	for i := range list {
		if list[i].Slug == "default" && list[i].Role == "" {
			list[i].Role = store.RoleOwner
		}
	}
	return list, err
}

// manages fails unless the caller is an owner or admin of workspace slug ("" = default): NotFound
// when not a member, Forbidden for another role.
func (a *api) manages(ctx context.Context, c *gin.Context, slug string) error {
	if slug == "" {
		return nil
	}
	list, err := a.workspaces(ctx, c)
	if err != nil {
		return err
	}
	for _, w := range list {
		if w.Slug != slug {
			continue
		}
		if w.Role == store.RoleOwner || w.Role == store.RoleAdmin {
			return nil
		}
		return &store.Error{Code: store.Forbidden, Message: "only an owner or admin of workspace " + slug + " can register a repository"}
	}
	return &store.Error{Code: store.NotFound, Message: "workspace " + slug + " not found"}
}

func (a *api) listWorkspaces(c *gin.Context) {
	list, err := a.workspaces(c.Request.Context(), c)
	respond(a, c, http.StatusOK, list, err)
}

// createWorkspace creates {"slug", "name"?} owned by the signed-in caller.
func (a *api) createWorkspace(c *gin.Context) {
	var in struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	w, err := a.st.CreateWorkspace(c.Request.Context(), store.NewWorkspace{
		Slug: in.Slug, Name: in.Name, Owner: a.callerLogin(c), Limit: a.perUser,
	})
	respond(a, c, http.StatusCreated, w, err)
}

// deleteWorkspace removes workspace :slug and all its data; the caller must be a person on the
// board who owns it and confirms the slug, as {"confirm": slug} or ?confirm=slug.
func (a *api) deleteWorkspace(c *gin.Context) {
	if !boardSession(c) {
		a.fail(c, &store.Error{Code: store.Forbidden, Message: "only a person on the board can delete a workspace"})
		return
	}
	confirm := c.Query("confirm")
	if c.Request.ContentLength != 0 {
		var in struct {
			Confirm string `json:"confirm"`
		}
		if err := bind(c, &in); err != nil {
			a.fail(c, err)
			return
		}
		confirm = in.Confirm
	}
	if err := a.st.DeleteWorkspace(c.Request.Context(), c.Param("slug"), confirm, a.callerLogin(c)); err != nil {
		a.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
