// Package server runs the CardOut HTTP server on a loopback address.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/version"
)

var (
	shutdownTimeout = 5 * time.Second
	readTimeout     = 30 * time.Second // lifted for MCP SSE GET streams
)

// Option configures New.
type Option func(*options)

type options struct {
	publicURL string
}

// WithPublicURL sets the origin used in robots.txt, the sitemaps and canonical
// links; u must come from ParsePublicURL. Empty keeps the request Host.
func WithPublicURL(u string) Option {
	return func(o *options) { o.publicURL = u }
}

// New returns the gin handler serving the API and the embedded web assets.
func New(logger zerolog.Logger, assets fs.FS, st store.Store, opts ...Option) http.Handler {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(requestLog(logger), gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, err any) {
		logger.Error().
			Interface("panic", err).
			Str("method", c.Request.Method).
			Str("path", c.Request.URL.Path).
			Msg("panic recovered")
		errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
	}))

	r.GET("/api/version", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"name":    "cardout",
			"version": version.Version,
			"commit":  version.Commit,
		})
	})

	registerAPI(r, logger, st)
	registerSkill(r, logger)
	registerSEO(r, logger, st, o.publicURL)
	r.Any("/mcp", gin.WrapH(newMCP(st, logger)))

	files := http.FileServerFS(assets)
	r.NoRoute(func(c *gin.Context) {
		if c.Request.URL.Path == "/api" || strings.HasPrefix(c.Request.URL.Path, "/api/") {
			errorJSON(c, http.StatusNotFound, string(store.NotFound), "not found")
			return
		}
		c.Header("Cache-Control", "no-cache")
		files.ServeHTTP(c.Writer, c.Request)
	})
	return r
}

// Run listens on the loopback address listen and serves h until ctx is done.
// The Host/Origin guard is bound to the port of the actual listener.
func Run(ctx context.Context, listen string, h http.Handler, logger zerolog.Logger) error {
	if err := validateListen(listen); err != nil {
		return err
	}

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	if err := checkLoopback(ln.Addr()); err != nil {
		ln.Close()
		return err
	}
	guard, err := hostGuard(h, ln.Addr().String(), logger)
	if err != nil {
		ln.Close()
		return err
	}

	srv := newHTTPServer(securityHeaders(guard))
	srv.BaseContext = func(net.Listener) context.Context {
		return context.WithValue(context.Background(), stopKey{}, ctx)
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	logger.Info().Msgf("listening on http://%s", ln.Addr())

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
		srv.Close()
		return err
	}
	logger.Info().Msg("server stopped")
	return nil
}

func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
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
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func validateListen(listen string) error {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", listen, err)
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("listen address %q is not loopback (use 127.0.0.1, [::1] or localhost)", listen)
}

// hostGuard rejects requests whose Host or Origin is not the listener itself
// (its IP, 127.0.0.1, localhost or [::1] on the listener's port).
func hostGuard(next http.Handler, listenAddr string, logger zerolog.Logger) (http.Handler, error) {
	ip, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return nil, err
	}

	allowed := map[string]bool{}
	for _, host := range []string{ip, "127.0.0.1", "localhost", "::1"} {
		hostPort := net.JoinHostPort(host, port)
		allowed[hostPort] = true
		if port == "80" {
			allowed[strings.TrimSuffix(hostPort, ":80")] = true
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		originHost, isHTTP := strings.CutPrefix(origin, "http://")
		if !allowed[r.Host] || (origin != "" && (!isHTTP || !allowed[originHost])) {
			http.Error(w, "forbidden", http.StatusForbidden)
			logger.Warn().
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

func requestLog(logger zerolog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		defer func() { logRequest(logger, c.Request, c.Writer.Status(), start) }()
		c.Next()
	}
}

func logRequest(logger zerolog.Logger, r *http.Request, status int, start time.Time) {
	var ev *zerolog.Event
	switch {
	case status >= 500:
		ev = logger.Error()
	case status >= 400:
		ev = logger.Warn()
	default:
		ev = logger.Debug()
	}
	ev.Str("method", r.Method).
		Str("path", r.URL.Path).
		Int("status", status).
		Dur("latency", time.Since(start)).
		Msg("request")
}
