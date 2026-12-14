// Package server runs the CardOut HTTP server on a loopback address, or on any
// address in public mode where remote clients reach only the SEO surface.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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
	"github.com/cmj0121/cardout/internal/version"
)

var (
	shutdownTimeout  = 5 * time.Second
	readTimeout      = 30 * time.Second // lifted for long-lived SSE streams (board events and MCP GET)
	gateWriteTimeout = 10 * time.Second // per request let through remoteGate
	writeTimeout     = 3 * time.Minute  // per request; above card_wait's longest wait (maxWaitSeconds)
)

// Option configures New.
type Option func(*options)

type options struct {
	publicURL  string
	reader     gitsrc.Reader
	mergeLoop  context.Context
	mergeWG    *sync.WaitGroup
	auth       *AuthConfig
	githubAPI  gitsrc.GitHubAPI
	drain      *Drain
	service    *ServiceConfig
	workspaces int // how many workspaces one login may own
	admins     []string
	limits     RateLimits

	app           repocreds.GitHubApp // nil without a GitHub App
	webhookSecret string
	appClientOK   bool // the start-up check found sign-in on the App's own client ID
	workerShare   int  // background jobs of a kind one workspace runs at a time; 0 = fairpool.DefaultShare
}

// Drain is the flag a graceful stop sets when it begins: from then on /readyz answers
// 503 draining, new event and MCP streams are refused and card_wait returns at once,
// while other routes keep serving.
type Drain struct {
	on   atomic.Bool
	once sync.Once
	done chan struct{}
}

func (d *Drain) init() { d.once.Do(func() { d.done = make(chan struct{}) }) }

// Start begins the drain; it cannot be undone.
func (d *Drain) Start() {
	d.init()
	if d.on.CompareAndSwap(false, true) {
		close(d.done)
	}
}

// Draining reports whether the drain has begun; a nil Drain never drains.
func (d *Drain) Draining() bool { return d != nil && d.on.Load() }

// Done is closed once the drain begins; a nil Drain's is never closed.
func (d *Drain) Done() <-chan struct{} {
	if d == nil {
		return nil
	}
	d.init()
	return d.done
}

// WithDrain makes the server report and honour d.
func WithDrain(d *Drain) Option {
	return func(o *options) { o.drain = d }
}

// drainingKey marks, in a gin context, a 503 the drain is expected to cause, so it is not logged as an error.
const drainingKey = "cardout.draining"

// refuseDraining answers a stream asked for while the server drains.
func refuseDraining(c *gin.Context) {
	c.Set(drainingKey, true)
	errorJSON(c, http.StatusServiceUnavailable, "unavailable", "server is draining")
}

// WithAuth enables GitHub sign-in with cfg; without it the board has no sign-in and
// every write acts as local.
func WithAuth(cfg AuthConfig) Option {
	return func(o *options) { o.auth = &cfg }
}

// WithGitHubAPI sets the GitHub API that sign-in, the repo picker and, with WithMergeCheck,
// the issue sync go through.
func WithGitHubAPI(api gitsrc.GitHubAPI) Option {
	return func(o *options) { o.githubAPI = api }
}

// WithMergeCheck makes New start the scheduled merge check, the workspaces' plan settling and,
// with WithGitHubAPI, the issue sync, which run until ctx is done. A non-nil wg is done when they have returned, so the
// caller can wait before closing the store.
func WithMergeCheck(ctx context.Context, wg *sync.WaitGroup) Option {
	return func(o *options) { o.mergeLoop, o.mergeWG = ctx, wg }
}

// WithWorkerShare sets how many merge checks, and how many issue syncs, one workspace runs at a
// time; n below 1 keeps fairpool.DefaultShare.
func WithWorkerShare(n int) Option {
	return func(o *options) { o.workerShare = n }
}

// WithGitHubApp enables the GitHub App: workspaces link an installation of app, and the
// repositories it covers read with its tokens. webhookSecret verifies its webhooks.
func WithGitHubApp(app repocreds.GitHubApp, webhookSecret string) Option {
	return func(o *options) { o.app, o.webhookSecret = app, webhookSecret }
}

// WithAppClientVerified records that the start-up check found sign-in on the GitHub App's own
// client ID; without it the server checks again when the board reads the installation.
func WithAppClientVerified() Option {
	return func(o *options) { o.appClientOK = true }
}

// WithReader sets the Reader the server reads repositories through. Without it
// every remote read is unsupported, so no repository can be imported.
func WithReader(rd gitsrc.Reader) Option {
	return func(o *options) { o.reader = rd }
}

// WithPublicURL sets the origin used in robots.txt, the sitemaps and canonical
// links; u must come from ParsePublicURL. Empty keeps the request Host. Passed
// to Run it enables public mode: any listen address, and u's host allowed.
func WithPublicURL(u string) Option {
	return func(o *options) { o.publicURL = u }
}

// New returns the gin handler serving the API and the embedded web assets.
func New(logger zerolog.Logger, assets fs.FS, st store.Store, opts ...Option) http.Handler {
	o := options{workspaces: DefaultWorkspacesPerUser, limits: DefaultRateLimits}
	for _, opt := range opts {
		opt(&o)
	}
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	b := notify.NewBroker(logger, streamCaps)
	waiters := new(atomic.Int64)
	met := newMetrics(b, o.drain, waiters)
	r.Use(requestIDMiddleware(logger, trustedProxies(o)), requestLog(logger), met.middleware(), gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, err any) {
		reqLog(c.Request.Context(), &logger).Error().
			Interface("panic", err).
			Str("method", c.Request.Method).
			Str("path", c.Request.URL.Path).
			Msg("panic recovered")
		errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
	}))

	st = notify.Wrap(st, b, reqLog)
	var rd gitsrc.Reader = offline{}
	if o.reader != nil {
		rd = o.reader
	}
	var au *auth
	var accounts *repocreds.AccountTokens // nil without GitHub sign-in
	if o.auth != nil {
		au = newAuth(*o.auth, o.githubAPI, st, logger)
		au.selfServe = o.workspaces > 0 && st.MultiWorkspace()
		accounts = repocreds.NewAccountTokens(st, au.refresh, logger, reqLog)
	}
	var tokens *repocreds.AppTokens // nil without a GitHub App
	if o.app != nil {
		tokens = repocreds.NewAppTokens(o.app)
	}
	creds := repocreds.New(st, tokens, accounts)
	checks := []mergecheck.Option{mergecheck.WithShare(o.workerShare), mergecheck.WithCounter(met.mergeCheck), mergecheck.WithRequestLog(reqLog)}
	if o.mergeLoop != nil {
		checks = append(checks, mergecheck.WithLoop(o.mergeLoop))
	}
	mc := mergecheck.New(st, rd, creds, logger, checks...)
	if au != nil {
		au.onSignIn = mc.RereadLogin
	}
	if o.mergeLoop != nil {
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
	}
	if o.githubAPI != nil && o.mergeLoop != nil {
		is := issuesync.New(st, o.githubAPI, creds, o.workerShare, b.Watch(), logger)
		if o.mergeWG != nil {
			o.mergeWG.Go(func() { is.Run(o.mergeLoop) })
		} else {
			go is.Run(o.mergeLoop)
		}
	}
	var svc *service
	if o.service != nil {
		svc = &service{cfg: *o.service, au: au, st: st, assets: assets, logger: logger}
		if au != nil {
			au.owner = o.service.Owner
			au.scheme = svc.scheme
		}
		r.Use(svc.gate)
	}
	public, _ := publicHostSet(o.publicURL)
	lim := newLimiter(o.limits, svc, public)
	if svc != nil {
		svc.lim = lim
	}
	r.Use(lim.middleware)

	r.GET("/api/version", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"name":    "cardout",
			"version": version.Version,
			"commit":  version.Commit,
		})
	})
	registerAuth(r, au)
	if svc != nil && au != nil {
		registerOAuth(r, newOAuth(au, svc.scheme, logger))
	}
	a := registerAPI(r, logger, st, b, mc, rd, creds, au, o.githubAPI, o.drain, o.workspaces, o.service != nil, o.admins, lim)
	registerInstallation(r, a, o.app, tokens, o.appClientOK)
	registerWebhook(r, st, mc, creds, tokens, o.app, o.webhookSecret, svc, logger)
	var serviceOrigin string
	if o.service != nil {
		serviceOrigin = o.publicURL
	}
	registerSkill(r, logger, serviceOrigin, o.service != nil && o.service.Token != "")
	registerSEO(r, logger, st, o.publicURL)
	registerProbes(r, logger, st, o.drain)
	met.register(r)
	mcpRaw := newMCP(st, mc, logger, o.service != nil, o.drain, waiters)
	mcpH, mcpToken := gin.WrapH(mcpRaw), gin.WrapH(mcpAgentToken(mcpRaw))
	r.Any("/mcp", func(c *gin.Context) {
		if c.Request.Method == http.MethodGet && o.drain.Draining() {
			refuseDraining(c)
			return
		}
		if tokenOf(c.Request.Context()) != nil {
			mcpToken(c)
			return
		}
		mcpH(c)
	})

	files := http.FileServerFS(assets)
	r.NoRoute(func(c *gin.Context) {
		if isAPIPath(c.Request.URL.Path) {
			errorJSON(c, http.StatusNotFound, string(core.NotFound), "not found")
			return
		}
		c.Header("Cache-Control", "no-cache")
		files.ServeHTTP(c.Writer, c.Request)
	})
	return r
}

// Run listens on listen and serves h until ctx is done. listen must be loopback
// unless WithPublicURL is given. The Host/Origin guard is bound to the port of
// the actual listener; non-loopback clients reach only the SEO surface. With
// WithService (which needs WithPublicURL) any peer reaches what New's service
// gate lets it.
func Run(ctx context.Context, listen string, h http.Handler, logger zerolog.Logger, opts ...Option) error {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if err := checkService(o); err != nil {
		return err
	}
	public := o.publicURL != ""
	if err := validateListen(listen, public); err != nil {
		return err
	}

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	if !public {
		if err := checkLoopback(ln.Addr()); err != nil {
			return errors.Join(err, ln.Close())
		}
	}
	var gate http.Handler
	if o.service != nil {
		gate = serviceGate(h)
	} else if gate, err = remoteGate(h, o.publicURL, o.webhookSecret != "", logger); err != nil {
		return errors.Join(err, ln.Close())
	}
	guard, err := hostGuard(gate, ln.Addr().String(), o.publicURL, logger)
	if err != nil {
		return errors.Join(err, ln.Close())
	}

	srv := newHTTPServer(withRequestID(securityHeaders(guard), logger, trustedProxies(o)))
	srv.BaseContext = func(net.Listener) context.Context {
		return context.WithValue(context.Background(), stopKey{}, ctx)
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	logger.Info().Msgf("listening on http://%s", ln.Addr())
	if o.service != nil {
		logger.Info().Str("public_url", o.publicURL).
			Msg("service mode: every request but the probes, the SEO pages and sign-in needs the bearer token, an OAuth access token or the owner's session")
	} else if public {
		logger.Info().Str("public_url", o.publicURL).
			Msg("public mode: only robots.txt, sitemaps, /r/<hash>, /w/<slug>/r/<hash>, /healthz and /readyz are reachable from remote clients")
	}

	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return errors.Join(err, srv.Close())
	}
	logger.Info().Msg("server stopped")
	return nil
}

// newHTTPServer serves h with a writeTimeout write deadline on every request; the SSE streams
// (board events and MCP GET) replace it with their own.
func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeDeadline(w, writeTimeout)
			h.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       readTimeout,
		IdleTimeout:       120 * time.Second,
	}
}

// checkLoopback rejects a listener bound to a non-loopback IP, e.g. when
// "localhost" resolves to an external address.
func checkLoopback(addr net.Addr) error {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		return fmt.Errorf("listener address %s is not loopback", addr)
	}
	return nil
}

// securityHeaders sets anti-framing and content hardening headers on every response.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' https://avatars.githubusercontent.com; frame-ancestors 'none'; base-uri 'none'; object-src 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// validateListen checks listen's form and, unless public, that it is loopback.
func validateListen(listen string, public bool) error {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", listen, err)
	}
	if public || host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("listen address %q is not loopback (use 127.0.0.1, [::1] or localhost, or set --public-url)", listen)
}

// hostGuard rejects requests whose Host or Origin is not the listener itself
// (its loopback IP, 127.0.0.1, localhost or [::1] on the listener's port) or the
// host of publicURL (from ParsePublicURL; empty for none).
func hostGuard(next http.Handler, listenAddr, publicURL string, logger zerolog.Logger) (http.Handler, error) {
	ip, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return nil, err
	}

	hosts := []string{"127.0.0.1", "localhost", "::1"}
	if lip := net.ParseIP(ip); lip != nil && lip.IsLoopback() {
		hosts = append(hosts, ip)
	}
	allowed := map[string]bool{}
	origins := map[string]bool{}
	for _, host := range hosts {
		hostPort := net.JoinHostPort(host, port)
		allowed[hostPort] = true
		origins["http://"+hostPort] = true
		if port == "80" {
			bare := strings.TrimSuffix(hostPort, ":80")
			allowed[bare] = true
			origins["http://"+bare] = true
		}
	}
	if publicURL != "" {
		u, err := url.Parse(publicURL)
		if err != nil {
			return nil, err
		}
		for _, h := range publicHosts(u) {
			allowed[h] = true
			origins[u.Scheme+"://"+h] = true
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if !allowed[r.Host] || (origin != "" && !origins[origin]) {
			http.Error(w, "forbidden", http.StatusForbidden)
			reqLog(r.Context(), &logger).Warn().
				Str("method", r.Method).
				Str("path", r.URL.Path).
				Str("host", r.Host).
				Str("origin", origin).
				Int("status", http.StatusForbidden).
				Msg("request rejected")
			return
		}
		next.ServeHTTP(w, r)
	}), nil
}

// publicHosts returns the lowercased Host forms of u: its host, with and
// without the scheme's default port when it uses that port.
func publicHosts(u *url.URL) []string {
	host := strings.ToLower(u.Host)
	def := map[string]string{"http": "80", "https": "443"}[u.Scheme]
	switch u.Port() {
	case def:
		return []string{host, strings.TrimSuffix(host, ":"+def)}
	case "":
		return []string{host, host + ":" + def}
	}
	return []string{host}
}

// remoteGate serves only GET/HEAD of the SEO surface and the probes, and with webhook the GitHub
// App's POST /webhooks/github, to non-loopback peers and,
// in public mode, to any request whose Host is publicURL's or that carries a
// forwarding header (a same-host proxy makes every peer loopback); everything
// else gets a plain 404. Requests it lets through get a
// gateWriteTimeout write deadline. RemoteAddr is the TCP peer: forwarding
// headers are not trusted, and an unparseable address counts as remote.
func remoteGate(next http.Handler, publicURL string, webhook bool, logger zerolog.Logger) (http.Handler, error) {
	public, err := publicHostSet(publicURL)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if localRequest(r, public) {
			next.ServeHTTP(w, r)
			return
		}
		if openRead(r) || webhook && openWebhook(r) {
			writeDeadline(w, gateWriteTimeout)
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
		reqLog(r.Context(), &logger).Debug().
			Str("method", r.Method).
			Str("path", r.URL.Path).
			Str("host", r.Host).
			Str("remote", r.RemoteAddr).
			Int("status", http.StatusNotFound).
			Msg("remote request rejected")
	}), nil
}

// publicHostSet is the set of publicURL's hosts, empty for none.
func publicHostSet(publicURL string) (map[string]bool, error) {
	public := map[string]bool{}
	if publicURL == "" {
		return public, nil
	}
	u, err := url.Parse(publicURL)
	if err != nil {
		return nil, err
	}
	for _, h := range publicHosts(u) {
		public[h] = true
	}
	return public, nil
}

// localRequest reports whether r is local by remoteGate's rule: a loopback peer, not for a public
// host and, in public mode, without a forwarding header. public is publicHostSet's.
func localRequest(r *http.Request, public map[string]bool) bool {
	return isLoopbackPeer(r.RemoteAddr) && !public[strings.ToLower(r.Host)] && (len(public) == 0 || !forwarded(r))
}

// forwarded reports whether r carries any forwarding header; values are never trusted.
func forwarded(r *http.Request) bool {
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded", "X-Real-Ip"} {
		if _, ok := r.Header[h]; ok {
			return true
		}
	}
	return false
}

func isLoopbackPeer(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

var readyTimeout = 2 * time.Second

// readyTTL is how long a /readyz result is reused, so a flood of the public,
// unauthenticated probe costs at most about one database check per readyTTL.
var readyTTL = time.Second

// readiness runs Store.Ready at most once per ttl: concurrent callers wait for the
// check in flight and share its result, ok or not.
type readiness struct {
	st  store.Health
	ttl time.Duration
	now func() time.Time

	mu  sync.Mutex
	at  time.Time // when err was checked; zero before the first check
	err error
}

func (r *readiness) check(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.at.IsZero() && r.now().Sub(r.at) < r.ttl {
		return r.err
	}
	// Detached from the caller, so one client giving up does not fail the
	// result every waiter shares.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readyTimeout)
	defer cancel()
	r.err = r.st.Ready(ctx)
	r.at = r.now()
	return r.err
}

// registerProbes serves /healthz, which never touches the store, and /readyz,
// which reports Store.Ready, or draining once d has begun; the reason it is not
// ready is logged, never returned.
func registerProbes(r *gin.Engine, logger zerolog.Logger, st store.Health, d *Drain) {
	rd := &readiness{st: st, ttl: readyTTL, now: time.Now}
	health := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) }
	ready := func(c *gin.Context) {
		if d.Draining() {
			c.Set(drainingKey, true)
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "draining"})
			return
		}
		if err := rd.check(c.Request.Context()); err != nil {
			reqLog(c.Request.Context(), &logger).Warn().Err(err).Msg("not ready")
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "checks": gin.H{"db": "fail"}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready", "checks": gin.H{"db": "ok"}})
	}
	r.GET("/healthz", health)
	r.HEAD("/healthz", health)
	r.GET("/readyz", ready)
	r.HEAD("/readyz", ready)
}

func isProbePath(path string) bool { return path == "/healthz" || path == "/readyz" }

func isSEOPath(path string) bool {
	switch path {
	case "/robots.txt", "/sitemap.xml", "/sitemap.txt":
		return true
	}
	if hash, ok := strings.CutPrefix(path, "/r/"); ok {
		return isSegment(hash)
	}
	rest, ok := strings.CutPrefix(path, "/w/")
	if !ok {
		return false
	}
	slug, hash, ok := strings.Cut(rest, "/r/")
	return ok && isSegment(slug) && isSegment(hash)
}

// isSegment reports whether s is one non-empty path segment other than "." and "..".
func isSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.Contains(s, "/")
}

func requestLog(logger zerolog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		defer func() {
			logRequest(*reqLog(c.Request.Context(), &logger), c.Request, c.Writer.Status(), start, c.GetBool(drainingKey))
		}()
		c.Next()
	}
}

// logRequest logs r at a level set by status; draining marks a 503 the drain caused, logged at info.
func logRequest(logger zerolog.Logger, r *http.Request, status int, start time.Time, draining bool) {
	var ev *zerolog.Event
	switch {
	case draining:
		ev = logger.Info()
	case status >= 500:
		ev = logger.Error()
	case status >= 400:
		ev = logger.Warn()
	default:
		ev = logger.Debug()
	}
	ev.Str("method", r.Method).
		Str("path", r.URL.Path).
		Str("remote", r.RemoteAddr).
		Int("status", status).
		Dur("latency", time.Since(start)).
		Msg("request")
}
