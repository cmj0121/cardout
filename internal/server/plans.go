package server

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/store"
)

// WithAdmins sets the CardOut admins, by GitHub login: they alone define plans and put
// workspaces on them. None leaves it to the server's owner.
func WithAdmins(logins []string) Option {
	return func(o *options) { o.admins = logins }
}

// isAdmin reports whether who is a CardOut admin: one of the admins' logins, or with none set
// the server's owner.
func (a *api) isAdmin(who caller) bool {
	if len(a.admins) == 0 {
		return who.Owner
	}
	for _, l := range a.admins {
		if who.Login != "" && strings.EqualFold(l, who.Login) {
			return true
		}
	}
	return false
}

// admin lets through only a CardOut admin signed in on the board: a session sent with an
// Origin, which hostGuard has pinned to this server. A bearer or agent token is never enough.
func (a *api) admin(c *gin.Context) {
	who := a.caller(c)
	if c.GetString(credKey) != "session" || c.Request.Header.Get("Origin") == "" || who.Token != nil {
		a.fail(c, &store.Error{Code: store.Forbidden, Message: "the admin API takes a CardOut admin signed in on the board"})
		return
	}
	if !a.isAdmin(who) {
		a.fail(c, &store.Error{Code: store.Forbidden, Message: "only a CardOut admin (CARDOUT_ADMINS) can manage plans"})
	}
}

// audit logs an admin action: who did it, what and on what.
func (a *api) audit(c *gin.Context, action string, detail any) {
	who := a.caller(c)
	a.logger.Info().
		Str("actor", who.Login).
		Int64("actor_id", who.ID).
		Str("action", action).
		Interface("detail", detail).
		Msg("admin action")
}

// setPlan defines plan :name, or changes its limits, from {"maxRepos", "maxMembers",
// "maxCards"}; a limit null or left out is no limit.
func (a *api) setPlan(c *gin.Context) {
	var in struct {
		MaxRepos   *int `json:"maxRepos"`
		MaxMembers *int `json:"maxMembers"`
		MaxCards   *int `json:"maxCards"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	p, err := a.st.SetPlan(c.Request.Context(), store.Plan{Name: c.Param("name"), MaxRepos: in.MaxRepos, MaxMembers: in.MaxMembers, MaxCards: in.MaxCards})
	if err == nil {
		a.audit(c, "plan.set", p)
	}
	respond(a, c, http.StatusOK, p, err)
}

// assignPlan puts workspace :slug on {"plan"}.
func (a *api) assignPlan(c *gin.Context) {
	var in struct {
		Plan string `json:"plan"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	wp, err := a.st.AssignPlan(c.Request.Context(), workspaceSlug(c.Param("slug")), in.Plan)
	if err == nil {
		a.audit(c, "workspace.plan", gin.H{"workspace": wp.Workspace, "plan": wp.Plan.Name})
	}
	respond(a, c, http.StatusOK, wp, err)
}

// workspacePlan answers the request's workspace's plan, usage and state, to any of its members.
func (a *api) workspacePlan(c *gin.Context) {
	id, _ := store.WorkspaceOf(c.Request.Context())
	wp, err := a.st.WorkspacePlan(c.Request.Context(), id)
	respond(a, c, http.StatusOK, wp, err)
}
