package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"io/fs"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// ServiceConfig turns on service mode: every request outside the probes, the SEO surface
// and the sign-in surface must carry the bearer Token, an agent token (OAuth access tokens are
// agent tokens) or a board session, whatever its peer.
type ServiceConfig struct {
	// Token is the optional static bearer credential, compared in constant time; empty turns it
	// off, and then clients use agent tokens or sign in with OAuth (which needs GitHub sign-in).
	Token string
	// Owner is the owner's email, compared case-insensitively: only a GitHub account that lists it
	// verified signs in, and only sessions admitted under it authenticate.
	Owner string
	// TrustedProxies are the peers whose X-Forwarded-Proto and X-Forwarded-For are believed.
	TrustedProxies []netip.Prefix
}

// WithService enables service mode with cfg; pass it to both New and Run.
func WithService(cfg ServiceConfig) Option {
	return func(o *options) { o.service = &cfg }
}

var errBadCredential = errors.New("bad credential")

// serviceStore is what authenticating a request needs of the store.
type serviceStore interface {
	AgentTokenAuth(ctx context.Context, value string) (core.TokenAuth, error)
	OwnerLogin(ctx context.Context, ownerEmail string) (string, int64, error)
}

// service authenticates requests in service mode; au is nil when GitHub sign-in is off.
type service struct {
	cfg    ServiceConfig
	au     *auth
	st     serviceStore
	assets fs.FS // the board's files, open so a signed-out browser can show the sign-in screen
	logger zerolog.Logger
	lim    *limiter // counts a refused request against its address, which the limiter never sees
}

// authenticate returns the person r carries and the credential ("bearer", "agent" or "session").
// cred is empty when r carries none; an Authorization header that is neither the token nor a live
// agent token is errBadCredential. The static bearer acts as the owner, by the login of the
// owner's newest sign-in, or "owner" before any; an agent token as its member, limited to the
// token; a session as its account, the owner or a member of some workspace. A session's value is
// never a bearer credential, nor an agent token a session cookie.
func (s *service) authenticate(r *http.Request) (who caller, cred string, err error) {
	if h, ok := r.Header["Authorization"]; ok {
		scheme, tok, _ := strings.Cut(h[0], " ")
		if len(h) != 1 || !strings.EqualFold(scheme, "Bearer") || tok == "" {
			return caller{}, "", errBadCredential
		}
		if s.cfg.Token == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(s.cfg.Token)) != 1 {
			return s.agentBearer(r, tok)
		}
		who := caller{Login: "owner", Owner: true}
		if s.au != nil && s.cfg.Owner != "" {
			login, id, err := s.au.st.OwnerLogin(r.Context(), s.cfg.Owner)
			if err != nil {
				return caller{}, "", err
			}
			if login != "" {
				who.Login, who.ID = login, id
			}
		}
		return who, "bearer", nil
	}
	if s.au == nil {
		return caller{}, "", nil
	}
	sess, err := s.au.current(r)
	if err != nil {
		if core.CodeOf(err) == core.NotFound {
			return caller{}, "", nil
		}
		return caller{}, "", err
	}
	return s.au.caller(sess), "session", nil
}

// agentBearer authenticates tok as an agent token: a live one whose member is still in its
// workspace. Anything else, a session's value included, is a bad credential.
func (s *service) agentBearer(r *http.Request, tok string) (caller, string, error) {
	t, err := s.st.AgentTokenAuth(r.Context(), tok)
	if core.CodeOf(err) == core.NotFound {
		return caller{}, "", errBadCredential
	}
	if err != nil {
		return caller{}, "", err
	}
	return caller{ID: t.UserID, Login: t.Login, Token: &t}, "agent", nil
}

// reaches reports whether who may use p outside the API: the owner everything, an agent token
// MCP and the skill, anyone else none of it.
func reaches(who caller, p string) bool {
	if who.Owner || isAPIPath(p) || !protectedPath(p) {
		return true
	}
	return who.Token != nil && (p == "/mcp" || p == "/skill" || strings.HasPrefix(p, "/skill/"))
}

// gate lets an authenticated request through as its person and logs its non-read requests; a
// member who is not the owner reaches only the API, where each workspace checks its members, and,
// with an agent token, MCP and the skill; the rest of MCP, the skill and metrics answer forbidden. An unauthenticated request reaches only the
// open surface: 401 for the API, MCP, skill and metrics, else 404.
// The open pages outside the API pass before any credential is looked at, so they never reach the store.
func (s *service) gate(c *gin.Context) {
	r := c.Request
	if s.scheme(r) == "https" {
		c.Header("Strict-Transport-Security", "max-age=31536000")
	}
	if s.openPath(r) && !isAPIPath(r.URL.Path) {
		return
	}
	who, cred, err := s.authenticate(r)
	switch {
	case errors.Is(err, errBadCredential):
		s.unauthorized(c, "bad_bearer")
		return
	case err != nil:
		reqLog(c.Request.Context(), &s.logger).Error().Err(err).Str("path", r.URL.Path).Msg("session lookup failed")
		errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
		return
	case cred != "" && !reaches(who, r.URL.Path):
		errorJSON(c, http.StatusForbidden, "forbidden", "only the server's owner can use this")
		return
	case cred != "":
		c.Set(actorKey, core.Actor{Kind: "human", Name: who.Login})
		if who.Token != nil {
			// on the API an agent token acts under its own name, on behalf of its member, as a
			// person's script would; MCP tools name their agent themselves
			c.Set(actorKey, core.Actor{Kind: "human", Name: who.Token.Name, Member: who.Login})
			c.Request = c.Request.WithContext(withToken(store.ByTokenOf(r.Context(), who.Login), who.Token))
		}
		c.Set(callerKey, who)
		c.Set(credKey, cred)
		c.Next()
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			s.forwardedFor(r, reqLog(c.Request.Context(), &s.logger).Info().
				Str("cred", cred).
				Str("actor", who.Login).
				Str("method", r.Method).
				Str("path", r.URL.Path).
				Int("status", c.Writer.Status())).
				Msg("authenticated request")
		}
		return
	}
	if s.openPath(r) {
		return
	}
	if protectedPath(r.URL.Path) {
		s.unauthorized(c, "missing")
		return
	}
	http.Error(c.Writer, "not found", http.StatusNotFound)
	c.Abort()
}

// unauthorized logs why (missing or bad_bearer, never the presented token) and answers 401 with a
// Bearer challenge, as JSON under /api; 429 instead once its address has run out.
func (s *service) unauthorized(c *gin.Context, reason string) {
	if s.lim != nil && !s.lim.byAddress(c) {
		return
	}
	r := c.Request
	s.forwardedFor(r, reqLog(c.Request.Context(), &s.logger).Warn().Str("reason", reason).Str("method", r.Method).Str("path", r.URL.Path)).
		Msg("unauthenticated request refused")
	challenge := "Bearer"
	if s.au != nil {
		challenge += ` resource_metadata="` + resourceMetadataURL(s.scheme(r), r.Host) + `"`
		if reason == "bad_bearer" {
			challenge += `, error="invalid_token"`
		}
	}
	c.Header("WWW-Authenticate", challenge)
	if isAPIPath(c.Request.URL.Path) {
		errorJSON(c, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	http.Error(c.Writer, "unauthorized", http.StatusUnauthorized)
	c.Abort()
}

// forwardedFor adds r's X-Forwarded-For to ev when a trusted proxy sent it.
func (s *service) forwardedFor(r *http.Request, ev *zerolog.Event) *zerolog.Event {
	if ff := r.Header.Get("X-Forwarded-For"); ff != "" && s.trustedPeer(r) {
		ev = ev.Str("forwarded_for", ff)
	}
	return ev
}

// trustedPeer reports whether r's TCP peer is one of the trusted proxies.
func (s *service) trustedPeer(r *http.Request) bool { return peerIn(r, s.cfg.TrustedProxies) }

// peerIn reports whether r's TCP peer is in one of proxies.
func peerIn(r *http.Request, proxies []netip.Prefix) bool {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := ap.Addr().Unmap()
	for _, p := range proxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// trustedProxies returns the check for o's trusted proxies, nil outside service mode.
func trustedProxies(o options) func(*http.Request) bool {
	if o.service == nil {
		return nil
	}
	proxies := o.service.TrustedProxies
	return func(r *http.Request) bool { return peerIn(r, proxies) }
}

// scheme is r's scheme: https over TLS or when a trusted proxy says X-Forwarded-Proto: https, else http.
func (s *service) scheme(r *http.Request) string {
	if r.TLS != nil || s.trustedPeer(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return "https"
	}
	return "http"
}

// openPath reports whether r is on the surface service mode leaves open: the probes,
// the SEO pages, the sign-in routes, the OAuth routes (with GitHub sign-in), the session read
// and the board's files (/, and any file in the assets FS).
func (s *service) openPath(r *http.Request) bool {
	p := r.URL.Path
	switch p {
	case "/auth/github/login", "/auth/github/callback", "/auth/logout":
		return true
	}
	if s.au != nil && oauthPath(p) {
		return true
	}
	if openWebhook(r) {
		return true // signed with the webhook secret, which the webhook handler checks
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return isSEOPath(p) || isProbePath(p) || p == "/api/v1/session" || p == "/" || s.assetPath(p)
}

// assetPath reports whether p names a regular file of the board's assets, outside the
// API, MCP, skill and metrics routes.
func (s *service) assetPath(p string) bool {
	name := strings.TrimPrefix(p, "/")
	if s.assets == nil || protectedPath(p) || !fs.ValidPath(name) || name == "." {
		return false
	}
	fi, err := fs.Stat(s.assets, name)
	return err == nil && fi.Mode().IsRegular()
}

// protectedPath reports whether an unauthenticated request to p gets 401 rather than 404.
func protectedPath(p string) bool {
	return isAPIPath(p) || p == "/mcp" || p == "/skill" || strings.HasPrefix(p, "/skill/") || p == metricsPath
}

func isAPIPath(p string) bool { return p == "/api" || strings.HasPrefix(p, "/api/") }

// openRead reports whether r is a GET or HEAD of the SEO surface or the probes, the reads
// every gate lets through.
func openRead(r *http.Request) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && (isSEOPath(r.URL.Path) || isProbePath(r.URL.Path))
}

// openWebhook reports whether r is a GitHub App webhook, which GitHub sends without a credential.
func openWebhook(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == webhookPath
}

// writeDeadline gives a request d to answer in. A writer that cannot take a deadline answers
// ErrNotSupported and the request runs without it.
func writeDeadline(w http.ResponseWriter, d time.Duration) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
}

// serviceGate gives GET/HEAD of the SEO surface and the probes the shorter gateWriteTimeout
// write deadline; every other request keeps newHTTPServer's. New's service gate does the
// authentication.
func serviceGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if openRead(r) {
			writeDeadline(w, gateWriteTimeout)
		}
		next.ServeHTTP(w, r)
	})
}

// checkService rejects service mode without a public URL, whose host the guard allows.
func checkService(o options) error {
	if o.service != nil && o.publicURL == "" {
		return errors.New("service mode needs a public URL")
	}
	return nil
}
