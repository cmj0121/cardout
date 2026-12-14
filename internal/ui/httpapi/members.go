// The members of a workspace.

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// managedWorkspace returns the request's workspace when the caller (role, recorded by enter) may
// manage its members or grants (what), an owner or admin; else it answers forbidden and ok is false.
func (a *api) managedWorkspace(c *gin.Context, what string) (id int64, role string, ok bool) {
	role = c.GetString(roleKey)
	if a.caller(c).Token != nil {
		a.fail(c, &core.Error{Code: core.Forbidden, Message: "an agent token cannot manage a workspace's " + what})
		return 0, "", false
	}
	if role != core.RoleOwner && role != core.RoleAdmin {
		a.fail(c, &core.Error{Code: core.Forbidden, Message: "only an owner or admin of this workspace can manage its " + what})
		return 0, "", false
	}
	id, _ = store.WorkspaceOf(c.Request.Context())
	return id, role, true
}

func (a *api) listMembers(c *gin.Context) {
	id, _, ok := a.managedWorkspace(c, "members")
	if !ok {
		return
	}
	list, err := a.st.ListMembers(c.Request.Context(), id)
	respond(a, c, http.StatusOK, list, err)
}

// addMember adds {"login", "role"?} (default member) to the workspace at once, with no step to
// accept. The login is read from GitHub for its user id, which identifies the member from then on.
func (a *api) addMember(c *gin.Context) {
	id, by, ok := a.managedWorkspace(c, "members")
	if !ok {
		return
	}
	var in struct {
		Login string `json:"login"`
		Role  string `json:"role"`
	}
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	if in.Role == "" {
		in.Role = core.RoleMember
	}
	u, err := a.githubUser(c, strings.TrimSpace(in.Login))
	if err != nil {
		a.fail(c, err)
		return
	}
	m, err := a.st.AddMember(c.Request.Context(), id, by, core.Member{UserID: u.ID, Login: u.Login, Role: in.Role})
	respond(a, c, http.StatusCreated, m, err)
}

// memberTimeout caps reading a new member's GitHub account.
const memberTimeout = 20 * time.Second

// githubUser reads the GitHub account login, with the caller's GitHub token when they have one:
// invalid when there is no such account, unavailable when GitHub could not answer.
func (a *api) githubUser(c *gin.Context, login string) (gitsrc.GitHubUser, error) {
	if login == "" {
		return gitsrc.GitHubUser{}, reqctx.Invalid("login is required")
	}
	if a.gh == nil {
		return gitsrc.GitHubUser{}, reqctx.Invalid("members are GitHub accounts: turn GitHub sign-in on to add them")
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), memberTimeout)
	defer cancel()
	u, err := a.gh.UserByLogin(ctx, a.githubToken(c), login)
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok && e.Reason == gitsrc.ReasonNotFound {
		return gitsrc.GitHubUser{}, reqctx.Invalid("GitHub account " + login + " not found")
	}
	if err != nil {
		return gitsrc.GitHubUser{}, &reqctx.UnavailableError{Msg: githubMessage(ctx, err)}
	}
	return u, nil
}

// githubToken is the GitHub token of the caller's session, or "" without one.
func (a *api) githubToken(c *gin.Context) string {
	ck, err := c.Request.Cookie(auth.SessionCookie)
	if err != nil || ck.Value == "" || a.au == nil {
		return ""
	}
	tok, err := a.st.SessionToken(c.Request.Context(), ck.Value)
	if err != nil {
		return ""
	}
	return tok
}

// memberID reads :id, a member's GitHub user id.
func memberID(c *gin.Context) (int64, error) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, reqctx.Invalid("a member is named by their GitHub user id")
	}
	return id, nil
}

// setMemberRole changes member :id's role to {"role"}.
func (a *api) setMemberRole(c *gin.Context) {
	ws, by, ok := a.managedWorkspace(c, "members")
	if !ok {
		return
	}
	user, err := memberID(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	m, err := a.st.SetMemberRole(c.Request.Context(), ws, by, user, in.Role)
	respond(a, c, http.StatusOK, m, err)
}

// removeMember removes member :id; their next request to the workspace answers not_found, and
// their open event streams of it end.
func (a *api) removeMember(c *gin.Context) {
	ws, by, ok := a.managedWorkspace(c, "members")
	if !ok {
		return
	}
	user, err := memberID(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.st.RemoveMember(c.Request.Context(), ws, by, user); err != nil {
		a.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
