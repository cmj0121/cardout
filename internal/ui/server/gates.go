// The outer handlers of the listener: the host guard, the remote and service gates and the security headers.

package server

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/surface"
	"github.com/rs/zerolog"
)

// Handler is h as Run serves it on a listener bound to listenAddr: behind the service gate, or
// the remote gate outside service mode, the host guard, the security headers and the request id.
// opts are Run's.
func Handler(h http.Handler, listenAddr string, logger zerolog.Logger, opts ...Option) (http.Handler, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	return o.guard(h, listenAddr, logger)
}

// guard wraps h in the listener's outer handlers, outermost first: the request id, the security
// headers, the host guard, then the service or remote gate.
func (o options) guard(h http.Handler, listenAddr string, logger zerolog.Logger) (http.Handler, error) {
	var gate http.Handler
	var err error
	if o.service != nil {
		gate = serviceGate(h)
	} else if gate, err = remoteGate(h, o.publicURL, o.webhookSecret != "", !o.noLocalOwner, logger); err != nil {
		return nil, err
	}
	guard, err := hostGuard(gate, listenAddr, o.publicURL, logger)
	if err != nil {
		return nil, err
	}
	return ops.WithRequestID(securityHeaders(guard), logger, trustedProxies(o)), nil
}

// securityHeaders sets anti-framing and content hardening headers on every response. Forms
// submit only to this server (the OAuth consent page widens form-action to its client's
// callback), and the board never writes markup or script through a DOM sink, so Trusted Types
// are required.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' https://avatars.githubusercontent.com; frame-ancestors 'none'; "+
			"base-uri 'none'; object-src 'none'; form-action 'self'; require-trusted-types-for 'script'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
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
		for _, h := range surface.PublicHosts(u) {
			allowed[h] = true
			origins[u.Scheme+"://"+h] = true
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if !allowed[r.Host] || (origin != "" && !origins[origin]) {
			http.Error(w, "forbidden", http.StatusForbidden)
			reqctx.Log(r.Context(), &logger).Warn().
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

// remoteGate serves only GET/HEAD of the SEO surface and the probes, and with hooks the GitHub
// App's POST /webhooks/github, to non-loopback peers, to any request that carries a
// forwarding header, with or without a public URL (a same-host proxy makes every peer
// loopback), and to any request whose Host is publicURL's; everything
// else gets a plain 404. Requests it lets through get a
// gateWriteTimeout write deadline. RemoteAddr is the TCP peer: forwarding
// headers are not trusted, and an unparseable address counts as remote. A same-host proxy
// that adds no forwarding header and keeps a loopback Host looks like a local browser and
// passes; with localOwner false (WithLocalOwner) a loopback peer is remote as well.
func remoteGate(next http.Handler, publicURL string, hooks, localOwner bool, logger zerolog.Logger) (http.Handler, error) {
	public, err := surface.PublicHostSet(publicURL)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if surface.LocalRequest(r, public, localOwner) {
			next.ServeHTTP(w, r)
			return
		}
		if surface.OpenRead(r) || hooks && surface.OpenWebhook(r) {
			reqctx.WriteDeadline(w, gateWriteTimeout)
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
		reqctx.Log(r.Context(), &logger).Debug().
			Str("method", r.Method).
			Str("path", r.URL.Path).
			Str("host", r.Host).
			Str("remote", r.RemoteAddr).
			Int("status", http.StatusNotFound).
			Msg("remote request rejected")
	}), nil
}

// serviceGate gives GET/HEAD of the SEO surface and the probes the shorter gateWriteTimeout
// write deadline; every other request keeps newHTTPServer's. New's service gate does the
// authentication.
func serviceGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if surface.OpenRead(r) {
			reqctx.WriteDeadline(w, gateWriteTimeout)
		}
		next.ServeHTTP(w, r)
	})
}
