// Package httpapi serves the board's JSON API under /api/v1.
package httpapi

import (
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/sse"
)

// WorkspaceLimiter counts a request against a workspace's rate limit; false when it answered 429.
type WorkspaceLimiter interface {
	InWorkspace(c *gin.Context, id int64) bool
}

// Config is what the API is served from.
type Config struct {
	Store   store.Store
	Checker *mergecheck.Checker
	Reader  gitsrc.Reader     // probes a repository before it is stored
	Creds   *repocreds.Picker // picks the token a repository's issues are read with
	Streams *sse.Streams      // the event streams
	Logger  zerolog.Logger
	Limits  WorkspaceLimiter

	SignIn  *auth.SignIn         // nil while GitHub sign-in is off
	GitHub  gitsrc.GitHubAPI     // nil without one
	PerUser int                  // how many workspaces one login may own; 0 turns creating them off
	Service bool                 // service mode: the default workspace has members of its own
	Admins  *auth.Admins         // the CardOut admins; nil = the server's owner
	Alerts  *adminalert.Notifier // tells the CardOut admins of new repositories and deactivations; nil for none
	Review  *auth.RepoReview     // whose repositories wait for a CardOut admin; nil for nobody's

	App         repocreds.GitHubApp  // nil without a GitHub App
	AppTokens   *repocreds.AppTokens // nil without a GitHub App
	AppClientOK bool                 // the start-up check found sign-in on the App's own client ID
}

type api struct {
	st      store.Store
	streams *sse.Streams
	mc      *mergecheck.Checker
	rd      gitsrc.Reader
	creds   *repocreds.Picker
	logger  zerolog.Logger
	perUser int
	au      *auth.SignIn
	gh      gitsrc.GitHubAPI
	service bool
	admins  *auth.Admins
	limits  WorkspaceLimiter
	alerts  *adminalert.Notifier
	review  *auth.RepoReview

	alertTests alertGate
}

// Register serves the board's API under /api/v1, and the GitHub App's setup page.
func Register(r *gin.Engine, cfg Config) {
	a := &api{st: cfg.Store, streams: cfg.Streams, mc: cfg.Checker, rd: cfg.Reader, creds: cfg.Creds, logger: cfg.Logger,
		perUser: cfg.PerUser, au: cfg.SignIn, gh: cfg.GitHub, service: cfg.Service, admins: cfg.Admins, limits: cfg.Limits, alerts: cfg.Alerts,
		review: cfg.Review}
	au := a.au
	p := &picker{au: au, gh: a.gh, st: a.st, mc: a.mc, logger: a.logger, api: a}
	ii := &issueImporter{api: a, au: au, gh: a.gh}
	v1 := r.Group("/api/v1", au.Gate, a.audited)
	v1.GET("/workspaces", a.listWorkspaces)
	v1.POST("/workspaces", a.createWorkspace)
	v1.DELETE("/w/:slug", a.deleteWorkspace)
	v1.PUT("/admin/plans/:name", a.admin, a.setPlan)
	v1.PUT("/admin/w/:slug/plan", a.admin, a.assignPlan)
	v1.GET("/admin/audit", a.admin, a.serverAudit)
	if a.service { // outside it every signed-in user counts as the owner, so the rest answers 404
		admin := v1.Group("/admin", a.admin)
		admin.GET("/overview", a.adminOverview)
		admin.GET("/users", a.adminUsers)
		admin.GET("/users/:id", a.adminUser)
		admin.POST("/users/:id/deactivate", a.deactivateUser)
		admin.POST("/users/:id/reactivate", a.reactivateUser)
		admin.POST("/users/:id/signout", a.signOutUser)
		admin.GET("/repos", a.adminRepos)
		admin.POST("/repos/:hash/approve", a.decideRepo(true))
		admin.POST("/repos/:hash/reject", a.decideRepo(false))
		admin.GET("/workspaces", a.adminWorkspaces)
		admin.GET("/plans", a.adminPlans)
		admin.GET("/alerts", a.adminAlerts)
		admin.POST("/alerts/test", a.testAlerts)
	}
	// /api/v1/... is the default workspace; /api/v1/w/:slug/... the workspace :slug
	scoped := []*gin.RouterGroup{v1.Group("", a.inDefault), v1.Group("/w/:slug", a.inWorkspace)}
	for _, g := range scoped {
		g.GET("/github/repos", p.list)
		g.POST("/github/import", p.importRepos)
		g.GET("/overview", a.overview)
		g.GET("/plan", a.workspacePlan)
		g.GET("/events", a.allEvents)
		g.GET("/repos", a.listRepos)
		g.POST("/repos", a.createRepo)
		// a member or viewer reaches a repository, and its cards, only through a grant
		read, write, manage := a.repoAccess(auth.NeedRead), a.repoAccess(auth.NeedWrite), a.repoAccess(auth.NeedManage)
		g.PATCH("/repos/:hash", manage, a.updateRepo)
		g.DELETE("/repos/:hash", manage, a.deleteRepo)
		g.POST("/repos/:hash/refresh", write, a.refreshRepo)
		g.POST("/repos/:hash/link-login", manage, p.linkLogin)
		g.GET("/repos/:hash/cards", read, a.listCards)
		g.GET("/repos/:hash/counts", read, a.counts)
		g.GET("/repos/:hash/rules", read, a.rules)
		g.GET("/repos/:hash/runs", read, a.runs)
		g.GET("/repos/:hash/events", read, a.events)
		g.POST("/repos/:hash/cards", write, a.createCard)
		g.POST("/repos/:hash/merged/close", write, a.closeMerged)
		g.POST("/repos/:hash/issues/import", write, ii.importIssues)
		g.GET("/cards/:key", a.resolveKey, read, a.getCard)
		g.PATCH("/cards/:key", a.resolveKey, write, a.updateCard)
		g.GET("/cards/:key/ancestors", a.resolveKey, read, a.ancestors)
		g.GET("/cards/:key/tree", a.resolveKey, read, a.tree)
		g.POST("/cards/:key/tree", a.resolveKey, write, a.fileTrees)
		g.POST("/cards/:key/move", a.resolveKey, write, a.move)
		g.POST("/cards/:key/convert", a.resolveKey, write, a.convert)
		g.POST("/cards/:key/comments", a.resolveKey, write, a.comment)
		g.POST("/cards/:key/close", a.resolveKey, write, a.closeCard)
		g.POST("/cards/:key/unblock", a.resolveKey, write, a.unblock)
		g.POST("/cards/:key/queue", a.resolveKey, write, a.queue)
		g.POST("/cards/:key/unqueue", a.resolveKey, write, a.unqueue)
		g.GET("/members", a.listMembers)
		g.POST("/members", a.addMember)
		g.PATCH("/members/:id", a.setMemberRole)
		g.GET("/grants", a.listGrants)
		g.PUT("/grants", a.setGrant)
		g.DELETE("/grants", a.removeGrant)
		g.DELETE("/members/:id", a.removeMember)
		g.GET("/tokens", a.listTokens)
		g.POST("/tokens", a.createToken)
		g.DELETE("/tokens/:id", a.revokeToken)
		g.GET("/audit", a.workspaceAudit)
		g.GET("/export", a.exportWorkspace)
		g.POST("/import", a.importWorkspace)
	}
	registerInstallation(r, a, cfg.App, cfg.AppTokens, cfg.AppClientOK)
}

// fail answers err as reqctx.Fail does, logging what it hides with the API's logger.
func (a *api) fail(c *gin.Context, err error) {
	reqctx.Fail(c, &a.logger, err)
}

func respond[T any](a *api, c *gin.Context, status int, v T, err error) {
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(status, v)
}
