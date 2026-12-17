// The routes a CardOut admin reads the whole server through, deactivates users and reviews
// repositories with.

package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// alertNow is the clock of the alert test's repeat limit.
var alertNow = time.Now

// alertTestEvery is how often the server sends a test alert, whichever admin asks.
const alertTestEvery = 10 * time.Second

// alertTestTimeout bounds a test's sends and its audit row, which run on when the caller leaves.
const alertTestTimeout = 20 * time.Second

// alertGate holds when the last test alert went out, for every admin at once.
type alertGate struct {
	mu   sync.Mutex
	last time.Time
}

// take claims a test now; false, with how long until the next, within alertTestEvery of the last.
func (g *alertGate) take() (time.Duration, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := alertNow()
	if wait := g.last.Add(alertTestEvery).Sub(now); !g.last.IsZero() && wait > 0 {
		return wait, false
	}
	g.last = now
	return 0, true
}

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
// read status and ?review= as their review state, or the one whose hash is ?repo=.
func (a *api) adminRepos(c *gin.Context) {
	q, err := adminQuery(c)
	if err == nil {
		q.Status, err = oneOf(c, "status", core.ReadUnknown, core.ReadOK, core.ReadUnreadable, core.ReadNoURL)
	}
	if err == nil {
		q.Review, err = oneOf(c, "review", core.ReviewPending, core.ReviewApproved, core.ReviewRejected)
	}
	if q.Workspace = c.Query("workspace"); err == nil && q.Workspace != "" && !core.ValidSlug(q.Workspace) {
		err = reqctx.Invalid("workspace must be a workspace's slug")
	}
	if q.Repo = c.Query("repo"); err == nil && q.Repo != "" && !core.ValidHash(q.Repo) {
		err = reqctx.Invalid("repo must be a repository's hash")
	}
	if err != nil {
		a.fail(c, err)
		return
	}
	repos, total, err := a.st.AdminRepos(c.Request.Context(), q)
	list(a, c, "repos", repos, total, err)
}

// decideRepo approves or rejects repository :hash, whose URL must still be {"url"}, the one the
// admin was shown. An approval that changes
// the state starts the repository's first read.
func (a *api) decideRepo(approve bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var in struct {
			URL string `json:"url"`
		}
		if err := reqctx.Bind(c, &in); err != nil {
			a.fail(c, err)
			return
		}
		r, changed, err := a.st.DecideRepo(c.Request.Context(), c.Param("hash"), in.URL, approve, reqctx.Actor(c))
		if err == nil && changed && approve {
			a.mc.ReadLater(r.Hash)
		}
		respond(a, c, http.StatusOK, r, err)
	}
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

// adminAlerts names the alert channels that are on, never their settings.
func (a *api) adminAlerts(c *gin.Context) {
	channels := a.alerts.Channels()
	if channels == nil {
		channels = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"channels": channels})
}

// testAlerts sends a test message, naming the caller, to every channel once and answers each
// one's result; a conflict with no channel on, 429 within alertTestEvery of the last test. Each
// test is in the server-wide audit log. A caller who leaves mid-test stops neither the sends nor
// the row, and a row that cannot be written is logged while the results are still answered.
func (a *api) testAlerts(c *gin.Context) {
	if len(a.alerts.Channels()) == 0 {
		a.fail(c, core.Errorf(core.Conflict, "no alert channel is set: set CARDOUT_ALERT_SLACK_WEBHOOK, or CARDOUT_ALERT_TELEGRAM_TOKEN with CARDOUT_ALERT_TELEGRAM_CHAT"))
		return
	}
	if wait, ok := a.alertTests.take(); !ok {
		ops.TooMany(c, wait, "alert test")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), alertTestTimeout)
	defer cancel()
	results := a.alerts.Test(ctx, adminalert.Actor(reqctx.Actor(c)))
	if err := a.st.RecordAudit(ctx, core.AuditAlertsTest, gin.H{"results": results}); err != nil {
		reqctx.Log(ctx, &a.logger).Error().Err(err).Msg("alert test not audited")
	}
	c.JSON(http.StatusOK, gin.H{"results": results})
}
