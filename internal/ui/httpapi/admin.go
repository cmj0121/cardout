// The routes a CardOut admin reads the whole server through and deactivates users with.

package httpapi

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// adminQuery reads the search (?q=) and the page (?limit=, 1..core.MaxAdminPage, and ?offset=) of
// an admin list.
func adminQuery(c *gin.Context) (core.AdminQuery, error) {
	q := core.AdminQuery{Search: strings.TrimSpace(c.Query("q"))}
	if err := core.CheckLength(q.Search, "q", core.MaxAdminSearch); err != nil {
		return q, err
	}
	// PostgreSQL takes neither in a text
	if !utf8.ValidString(q.Search) || strings.ContainsRune(q.Search, 0) {
		return q, reqctx.Invalid("q must be valid UTF-8 text")
	}
	var err error
	if q.Limit, err = pageLimit(c, core.MaxAdminPage); err != nil {
		return q, err
	}
	if v := c.Query("offset"); v != "" {
		if q.Offset, err = strconv.Atoi(v); err != nil || q.Offset < 0 {
			return q, reqctx.Invalid("offset must be 0 or more")
		}
	}
	return q, nil
}

// oneOf reads the filter ?name=, which must be one of allowed when it is given.
func oneOf(c *gin.Context, name string, allowed ...string) (string, error) {
	v := c.Query(name)
	if v != "" && !slices.Contains(allowed, v) {
		return "", reqctx.Invalid(name + " must be one of " + strings.Join(allowed, ", "))
	}
	return v, nil
}

// list answers a page of an admin list as {name: items, "total"}.
func list[T any](a *api, c *gin.Context, name string, items []T, total int, err error) {
	respond(a, c, http.StatusOK, gin.H{name: items, "total": total}, err)
}

func (a *api) adminOverview(c *gin.Context) {
	out, err := a.st.AdminOverview(c.Request.Context())
	respond(a, c, http.StatusOK, out, err)
}

// adminUsers lists the users, ?state=active or deactivated ones alone, each saying whether they
// are protected from being deactivated.
func (a *api) adminUsers(c *gin.Context) {
	q, err := adminQuery(c)
	if err == nil {
		q.State, err = oneOf(c, "state", core.UserActive, core.UserDeactivated)
	}
	if err != nil {
		a.fail(c, err)
		return
	}
	protected, err := a.au.Protected(c.Request.Context())
	if err != nil {
		a.fail(c, err)
		return
	}
	users, total, err := a.st.AdminUsers(c.Request.Context(), q)
	type user struct {
		core.User
		Protected bool `json:"protected"`
	}
	out := make([]user, len(users))
	for i, u := range users {
		out[i] = user{User: u, Protected: protected(u.UserID)}
	}
	list(a, c, "users", out, total, err)
}

// userID reads :id, a user's GitHub user id. An account from before user ids has none, so no
// route but the list reaches it.
func userID(c *gin.Context) (int64, error) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, reqctx.Invalid("a user is named by their GitHub user id")
	}
	return id, nil
}

// adminUser answers user :id with their workspaces and the repositories borrowing their sign-in.
func (a *api) adminUser(c *gin.Context) {
	id, err := userID(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	protected, err := a.au.Protected(c.Request.Context())
	if err != nil {
		a.fail(c, err)
		return
	}
	u, err := a.st.AdminUser(c.Request.Context(), id)
	respond(a, c, http.StatusOK, struct {
		core.UserDetail
		Protected bool `json:"protected"`
	}{u, protected(id)}, err)
}

// deactivateUser deactivates user :id: conflict for a CardOut admin, the caller included, for the
// server's owner, and while the owner is not known yet.
func (a *api) deactivateUser(c *gin.Context) {
	id, err := userID(c)
	if err == nil {
		err = a.au.MayDeactivate(c.Request.Context(), id)
	}
	if err != nil {
		a.fail(c, err)
		return
	}
	u, err := a.st.DeactivateUser(c.Request.Context(), id)
	a.userChanged(c, adminalert.UserDeactivate, u, err)
	respond(a, c, http.StatusOK, u, err)
}

func (a *api) reactivateUser(c *gin.Context) {
	id, err := userID(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	u, err := a.st.ReactivateUser(c.Request.Context(), id)
	a.userChanged(c, adminalert.UserReactivate, u, err)
	respond(a, c, http.StatusOK, u, err)
}

// userChanged tells the CardOut admins that the caller deactivated or reactivated u, unless the
// change failed.
func (a *api) userChanged(c *gin.Context, kind adminalert.Kind, u core.User, err error) {
	if err == nil {
		a.alerts.Send(adminalert.Event{Kind: kind, Actor: adminalert.Actor(reqctx.Actor(c)), Items: []string{u.Login}})
	}
}

// signOutUser ends every session of user :id, an admin's too, and answers how many ended.
func (a *api) signOutUser(c *gin.Context) {
	id, err := userID(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	ended, err := a.st.EndSessions(c.Request.Context(), id)
	respond(a, c, http.StatusOK, gin.H{"ended": ended}, err)
}

// adminRepos lists the repositories of every workspace, or of ?workspace=, with ?status= as their
// read status.
func (a *api) adminRepos(c *gin.Context) {
	q, err := adminQuery(c)
	if err == nil {
		q.Status, err = oneOf(c, "status", core.ReadUnknown, core.ReadOK, core.ReadUnreadable, core.ReadNoURL)
	}
	if q.Workspace = c.Query("workspace"); err == nil && q.Workspace != "" && !core.ValidSlug(q.Workspace) {
		err = reqctx.Invalid("workspace must be a workspace's slug")
	}
	if err != nil {
		a.fail(c, err)
		return
	}
	repos, total, err := a.st.AdminRepos(c.Request.Context(), q)
	list(a, c, "repos", repos, total, err)
}

func (a *api) adminWorkspaces(c *gin.Context) {
	q, err := adminQuery(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	workspaces, total, err := a.st.AdminWorkspaces(c.Request.Context(), q)
	list(a, c, "workspaces", workspaces, total, err)
}

func (a *api) adminPlans(c *gin.Context) {
	plans, err := a.st.ListPlans(c.Request.Context())
	respond(a, c, http.StatusOK, gin.H{"plans": plans}, err)
}
