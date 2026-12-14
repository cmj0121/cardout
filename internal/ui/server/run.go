// Serving the handler on a listener until the server is stopped.

package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/rs/zerolog"
)

var (
	shutdownTimeout  = 5 * time.Second
	readTimeout      = 30 * time.Second // lifted for long-lived SSE streams (board events and MCP GET)
	gateWriteTimeout = 10 * time.Second // per request let through remoteGate
	writeTimeout     = 3 * time.Minute  // per request; above card_wait's longest wait (maxWaitSeconds)
)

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

	srv := newHTTPServer(ops.WithRequestID(securityHeaders(guard), logger, trustedProxies(o)))
	srv.BaseContext = func(net.Listener) context.Context {
		return reqctx.WithStop(context.Background(), ctx)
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
			reqctx.WriteDeadline(w, writeTimeout)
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

// checkService rejects service mode without a public URL, whose host the guard allows.
func checkService(o options) error {
	if o.service != nil && o.publicURL == "" {
		return errors.New("service mode needs a public URL")
	}
	return nil
}
