// Package server assembles the CardOut HTTP server from the ui packages and runs it on a loopback
// address, or on any address in public mode where remote clients reach only the SEO surface.
package server

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"sync/atomic"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/issuesync"
	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/app/settle"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/httpapi"
	"github.com/cmj0121/cardout/internal/ui/mcpapi"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/sse"
	"github.com/cmj0121/cardout/internal/ui/surface"
	"github.com/cmj0121/cardout/internal/ui/webhook"
	"github.com/cmj0121/cardout/internal/version"
)

// streamCaps are the caps on open event streams New's broker enforces.
var streamCaps = notify.DefaultCaps

// New returns the gin handler serving the API and the embedded web assets.
func New(logger zerolog.Logger, assets fs.FS, st store.Store, opts ...Option) http.Handler {
	o := options{limits: ops.DefaultRateLimits}
	for _, opt := range opts {
		opt(&o)
	}
	perUser := DefaultWorkspaces(o.service != nil)
	if o.workspaces != nil {
		perUser = *o.workspaces
	}
	trusted := trustedProxies(o)
	if o.service == nil {
		o.alerts = nil
	}
	var review *auth.RepoReview // nil while no repository is reviewed
	if o.repoReview && o.service != nil {
		review = auth.NewRepoReview(o.admins)
	}
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	b := notify.NewBroker(logger, streamCaps)
	waiters := new(atomic.Int64)
	met := ops.NewMetrics(b, o.drain, waiters)
	met.Database(st, logger)
	if o.counters == nil {
		o.counters = ops.NewCounters()
	}
	met.Count(o.counters)
	r.Use(ops.RequestID(logger, trusted), ops.RequestLog(logger), met.Middleware(), gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, err any) {
		reqctx.Log(c.Request.Context(), &logger).Error().
			Interface("panic", err).
			Str("method", c.Request.Method).
			Str("path", c.Request.URL.Path).
			Msg("panic recovered")
		reqctx.ErrorJSON(c, http.StatusInternalServerError, "internal", "internal error")
	}))

	st = notify.Wrap(st, b, reqctx.Log)
	var rd gitsrc.Reader = offline{}
	if o.reader != nil {
		rd = o.reader
	}
	var au *auth.SignIn
	var accounts *repocreds.AccountTokens // nil without GitHub sign-in
	if o.auth != nil {
		au = auth.NewSignIn(*o.auth, o.githubAPI, st, logger)
		au.SelfServe(perUser > 0 && st.MultiWorkspace())
		au.AdmitAdmins(o.admins)
		au.Alert(o.alerts)
		au.Review(review)
		au.RequireSession(o.requireSession && o.service == nil)
		accounts = repocreds.NewAccountTokens(st, au.Refresh, logger, reqctx.Log)
	}
	var tokens *repocreds.AppTokens // nil without a GitHub App
	if o.app != nil {
		tokens = repocreds.NewAppTokens(o.app)
	}
	creds := repocreds.New(st, tokens, accounts)
	checks := []mergecheck.Option{mergecheck.WithShare(o.workerShare), mergecheck.WithCounter(met.MergeCheck), mergecheck.WithRequestLog(reqctx.Log)}
	if o.mergeLoop != nil {
		checks = append(checks, mergecheck.WithLoop(o.mergeLoop))
	}
	mc := mergecheck.New(st, rd, creds, logger, checks...)
	if au != nil {
		au.OnSignIn(mc.RereadLogin)
	}
	st = rereading{Store: st, reread: mc.RereadLogin}
	startBackground(o, st, mc, creds, b, logger)
	var svc *auth.Service
	if o.service != nil {
		svc = auth.NewService(*o.service, au, st, assets, logger)
		svc.PublicURL(o.publicURL)
		r.Use(svc.Gate)
	}
	public, _ := surface.PublicHostSet(o.publicURL)
	lim := ops.NewLimiter(o.limits, trusted, public)
	if o.noLocalOwner {
		lim.NoLocalOwner()
	}
	if svc != nil {
		svc.LimitBy(lim)
	}
	r.Use(lim.Middleware)
	if au != nil {
		au.AddressBy(lim.AddressKey)
	}

	r.GET("/api/version", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"name":    "cardout",
			"version": version.Version,
			"commit":  version.Commit,
		})
	})
	auth.Register(r, au)
	if svc != nil && au != nil {
		auth.RegisterOAuth(r, au, svc.Scheme, logger)
	}
	httpapi.Register(r, httpapi.Config{
		Store: st, Checker: mc, Reader: rd, Creds: creds, Streams: sse.New(st, b, o.drain, logger), Logger: logger, Limits: lim,
		SignIn: au, GitHub: o.githubAPI, PerUser: perUser, Service: o.service != nil, Admins: o.admins, Alerts: o.alerts, Review: review,
		App: o.app, AppTokens: tokens, AppClientOK: o.appClientOK,
	})
	webhook.Register(r, st, mc, creds, tokens, o.app, o.webhookSecret, trusted, logger)
	var serviceOrigin string
	if o.service != nil {
		serviceOrigin = o.publicURL
	}
	ops.RegisterSkill(r, logger, serviceOrigin, o.service != nil && o.service.Token != "")
	ops.RegisterSEO(r, logger, st, o.publicURL)
	ops.RegisterProbes(r, logger, st, o.drain)
	met.Register(r)
	mcpapi.Register(r, st, mc, b, logger, o.service != nil, o.drain, waiters, o.alerts, review)

	files := http.FileServerFS(assets)
	r.NoRoute(func(c *gin.Context) {
		if surface.IsAPI(c.Request.URL.Path) {
			reqctx.ErrorJSON(c, http.StatusNotFound, string(core.NotFound), "not found")
			return
		}
		c.Header("Cache-Control", "no-cache")
		files.ServeHTTP(c.Writer, c.Request)
	})
	return r
}

// rereading is a store that, when a user is deactivated or reactivated, has the repositories
// borrowing their sign-in read again at once: without its token, or with it again.
type rereading struct {
	store.Store
	reread func(ctx context.Context, login string)
}

func (r rereading) DeactivateUser(ctx context.Context, user int64) (core.User, error) {
	return r.changed(ctx)(r.Store.DeactivateUser(ctx, user))
}

func (r rereading) ReactivateUser(ctx context.Context, user int64) (core.User, error) {
	return r.changed(ctx)(r.Store.ReactivateUser(ctx, user))
}

// changed passes on the result of a change to a user, re-reading after a successful one in
// whatever workspace the repositories are.
func (r rereading) changed(ctx context.Context) func(core.User, error) (core.User, error) {
	return func(u core.User, err error) (core.User, error) {
		if err == nil {
			r.reread(store.Unscoped(ctx), u.Login)
		}
		return u, err
	}
}

// startBackground starts, with WithMergeCheck, the scheduled merge check, the plan settling and,
// with a GitHub API, the issue sync, which run until the loop's context is done.
func startBackground(o options, st store.Store, mc *mergecheck.Checker, creds *repocreds.Picker, b *notify.Broker, logger zerolog.Logger) {
	if o.mergeLoop == nil {
		return
	}
	if o.mergeWG != nil {
		o.mergeWG.Go(func() {
			mc.Run(o.mergeLoop)
			mc.Drain()
		})
		o.mergeWG.Go(func() { settle.Loop(o.mergeLoop, st, logger) })
	} else {
		go mc.Run(o.mergeLoop)
		go settle.Loop(o.mergeLoop, st, logger)
	}
	if o.githubAPI != nil {
		wake, _ := b.Wake(notify.EveryWorkspace) // watched for as long as the server runs
		is := issuesync.New(st, o.githubAPI, creds, o.workerShare, wake, logger,
			issuesync.WithObserver(issuesync.Observer{Create: o.counters.IssueCreate, Waiting: o.counters.IssuesWaiting}))
		if o.mergeWG != nil {
			o.mergeWG.Go(func() { is.Run(o.mergeLoop) })
		} else {
			go is.Run(o.mergeLoop)
		}
	}
}
