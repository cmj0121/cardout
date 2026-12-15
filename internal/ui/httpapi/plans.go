// The plans a CardOut admin defines and puts workspaces on.

package httpapi

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// isAdmin reports whether who is a CardOut admin: one of the admins' logins, or with none set
// the server's owner in service mode. Outside service mode every signed-in person counts as the
// owner, so there only the admins' logins are admins.
func (a *api) isAdmin(who reqctx.Caller) bool {
	if len(a.admins) == 0 {
		return a.service && who.Owner
	}
	for _, l := range a.admins {
		if who.Login != "" && strings.EqualFold(l, who.Login) {
			return true
		}
	}
	return false
}

// admin lets through only a CardOut admin signed in on the board: a session, sent with an
// Origin (which the host guard has pinned to this server) unless it is a GET or HEAD, which a
// browser sends same-origin without one. A bearer or agent token is never enough.
func (a *api) admin(c *gin.Context) {
	who := a.caller(c)
	m := c.Request.Method
	needOrigin := m != http.MethodGet && m != http.MethodHead
	if reqctx.Cred(c) != reqctx.CredSession || needOrigin && c.Request.Header.Get("Origin") == "" || who.Token != nil {
		a.fail(c, &core.Error{Code: core.Forbidden, Message: "the admin API takes a CardOut admin signed in on the board"})
		return
	}
	if !a.isAdmin(who) {
		a.fail(c, &core.Error{Code: core.Forbidden, Message: "only a CardOut admin (CARDOUT_ADMINS) can manage plans"})
	}
}

// setPlan defines plan :name, or changes its limits, from {"maxRepos", "maxMembers",
// "maxCards"}; a limit null or left out is no limit.
func (a *api) setPlan(c *gin.Context) {
	var in struct {
		MaxRepos   *int `json:"maxRepos"`
		MaxMembers *int `json:"maxMembers"`
		MaxCards   *int `json:"maxCards"`
	}
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	p, err := a.st.SetPlan(c.Request.Context(), core.Plan{Name: c.Param("name"), MaxRepos: in.MaxRepos, MaxMembers: in.MaxMembers, MaxCards: in.MaxCards})
	respond(a, c, http.StatusOK, p, err)
}

// assignPlan puts workspace :slug on {"plan"}.
func (a *api) assignPlan(c *gin.Context) {
	var in struct {
		Plan string `json:"plan"`
	}
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	wp, err := a.st.AssignPlan(c.Request.Context(), auth.WorkspaceSlug(c.Param("slug")), in.Plan)
	respond(a, c, http.StatusOK, wp, err)
}

// workspacePlan answers the request's workspace's plan, usage and state, to any of its members.
func (a *api) workspacePlan(c *gin.Context) {
	id, _ := store.WorkspaceOf(c.Request.Context())
	wp, err := a.st.WorkspacePlan(c.Request.Context(), id)
	respond(a, c, http.StatusOK, wp, err)
}
