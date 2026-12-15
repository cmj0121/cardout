// The service-mode gate: every request outside the open surface needs a credential.

package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"io/fs"
	"net/http"
	"net/netip"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/surface"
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

var errBadCredential = errors.New("bad credential")

// serviceStore is what authenticating a request needs of the store.
type serviceStore interface {
	AgentTokenAuth(ctx context.Context, value string) (core.TokenAuth, error)
	OwnerLogin(ctx context.Context, ownerEmail string) (string, int64, error)
}

// AddressLimiter counts a request against its address; false when it answered 429.
type AddressLimiter interface {
	ByAddress(c *gin.Context) bool
}

// Service authenticates requests in service mode; au is nil when GitHub sign-in is off.
type Service struct {
	cfg    ServiceConfig
	au     *SignIn
	st     serviceStore
	assets fs.FS // the board's files, open so a signed-out browser can show the sign-in screen
	logger zerolog.Logger
	lim    AddressLimiter // counts a refused request against its address, which the limiter never sees
	// https is whether the public URL is https: cookies are then Secure on every request.
	https bool
	// plainHTTP logs, once, a request that arrived as plain http under an https public URL.
	plainHTTP sync.Once
}

// NewService is the service-mode gate of cfg. au, nil when GitHub sign-in is off, then admits only
// cfg.Owner, the CardOut admins and the members of a workspace, and reads a request's scheme as the gate does. assets
// are the board's files, which stay open.
func NewService(cfg ServiceConfig, au *SignIn, st serviceStore, assets fs.FS, logger zerolog.Logger) *Service {
	s := &Service{cfg: cfg, au: au, st: st, assets: assets, logger: logger}
	if au != nil {
		au.service = true
		au.owner = cfg.Owner
		au.scheme = s.Scheme
	}
	return s
}

// PublicURL tells the gate the server's public URL. An https one makes the sign-in cookies Secure
// (and __Host- prefixed) on every request, whatever scheme the request seems to arrive on: the
// browser is on the public URL, and a proxy that is not trusted or reports http must not drop
// the flag. A request that does seem plain http then logs one warning naming the setting to fix.
func (s *Service) PublicURL(u string) {
	s.https = strings.HasPrefix(u, "https://")
	if s.au != nil {
		s.au.httpsOnly = s.https
	}
}

// LimitBy makes the gate count each request it refuses against its address with lim.
func (s *Service) LimitBy(lim AddressLimiter) { s.lim = lim }

// authenticate returns the person r carries and the credential ("bearer", "agent" or "session").
// cred is empty when r carries none; an Authorization header that is neither the token nor a live
// agent token is errBadCredential. The static bearer acts as the owner, by the login of the
// owner's newest sign-in, or "owner" before any; an agent token as its member, limited to the
// token; a session as its account, the owner, an admin or a member of some workspace. A session's value is
// never a bearer credential, nor an agent token a session cookie.
func (s *Service) authenticate(r *http.Request) (who reqctx.Caller, cred string, err error) {
	if h, ok := r.Header["Authorization"]; ok {
		scheme, tok, _ := strings.Cut(h[0], " ")
		if len(h) != 1 || !strings.EqualFold(scheme, "Bearer") || tok == "" {
			return reqctx.Caller{}, "", errBadCredential
		}
		if s.cfg.Token == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(s.cfg.Token)) != 1 {
			return s.agentBearer(r, tok)
		}
		who := reqctx.Caller{Login: "owner", Owner: true}
		if s.au != nil && s.cfg.Owner != "" {
			login, id, err := s.au.st.OwnerLogin(r.Context(), s.cfg.Owner)
			if err != nil {
				return reqctx.Caller{}, "", err
			}
			if login != "" {
				who.Login, who.ID = login, id
			}
		}
		return who, reqctx.CredBearer, nil
	}
	if s.au == nil {
		return reqctx.Caller{}, "", nil
	}
	sess, err := s.au.Current(r)
	if err != nil {
		if core.CodeOf(err) == core.NotFound {
			return reqctx.Caller{}, "", nil
		}
		return reqctx.Caller{}, "", err
	}
	return s.au.Caller(sess), reqctx.CredSession, nil
}

// agentBearer authenticates tok as an agent token: a live one whose member is still in its
// workspace. Anything else, a session's value included, is a bad credential.
func (s *Service) agentBearer(r *http.Request, tok string) (reqctx.Caller, string, error) {
	t, err := s.st.AgentTokenAuth(r.Context(), tok)
	if core.CodeOf(err) == core.NotFound {
		return reqctx.Caller{}, "", errBadCredential
	}
	if err != nil {
		return reqctx.Caller{}, "", err
	}
	return reqctx.Caller{ID: t.UserID, Login: t.Login, Token: &t}, reqctx.CredAgent, nil
}

// reaches reports whether who may use p outside the API: the owner everything, an agent token
// MCP and the skill, anyone else none of it.
func reaches(who reqctx.Caller, p string) bool {
	if who.Owner || surface.IsAPI(p) || !surface.IsProtected(p) {
		return true
	}
	return who.Token != nil && (p == "/mcp" || p == "/skill" || strings.HasPrefix(p, "/skill/"))
}

// Gate lets an authenticated request through as its person and logs its non-read requests; a
// member who is not the owner reaches only the API, where each workspace checks its members, and,
// with an agent token, MCP and the skill; the rest of MCP, the skill and metrics answer forbidden.
// An unauthenticated request reaches only the open surface: 401 for the API, MCP, skill and
// metrics, else 404.
// The open pages outside the API pass before any credential is looked at, so they never reach the store.
func (s *Service) Gate(c *gin.Context) {
	r := c.Request
	if s.Scheme(r) == "https" {
		c.Header("Strict-Transport-Security", "max-age=31536000")
	} else if s.https && !surface.IsProbe(r.URL.Path) {
		s.plainHTTP.Do(func() {
			reqctx.Log(r.Context(), &s.logger).Warn().Bool("trusted_peer", s.TrustedPeer(r)).
				Msg("a request reached the server as plain http under an https --public-url: the TLS proxy in front is not " +
					"in --trusted-proxy (CARDOUT_TRUSTED_PROXY) or did not send X-Forwarded-Proto: https; behind the compose " +
					"Caddy with another TLS terminator in front, set CARDOUT_PROXY_TRUSTED to it. Cookies stay Secure, HSTS is not sent")
		})
	}
	if s.openPath(r) && !surface.IsAPI(r.URL.Path) {
		return
	}
	who, cred, err := s.authenticate(r)
	switch {
	case errors.Is(err, errBadCredential):
		s.unauthorized(c, "bad_bearer")
		return
	case err != nil:
		reqctx.Log(c.Request.Context(), &s.logger).Error().Err(err).Str("path", r.URL.Path).Msg("session lookup failed")
		reqctx.ErrorJSON(c, http.StatusInternalServerError, "internal", "internal error")
		return
	case cred != "" && !reaches(who, r.URL.Path):
		reqctx.ErrorJSON(c, http.StatusForbidden, "forbidden", "only the server's owner can use this")
		return
	case cred != "":
		by := core.Actor{Kind: "human", Name: who.Login}
		if who.Token != nil {
			// on the API an agent token acts under its own name, on behalf of its member, as a
			// person's script would; MCP tools name their agent themselves
			by = core.Actor{Kind: "human", Name: who.Token.Name, Member: who.Login}
			c.Request = c.Request.WithContext(reqctx.WithToken(store.ByTokenOf(r.Context(), who.Login), who.Token))
		}
		reqctx.Authenticate(c, by, who, cred)
		c.Next()
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			s.forwardedFor(r, reqctx.Log(c.Request.Context(), &s.logger).Info().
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
	if surface.IsProtected(r.URL.Path) {
		s.unauthorized(c, "missing")
		return
	}
	http.Error(c.Writer, "not found", http.StatusNotFound)
	c.Abort()
}

// unauthorized logs why (missing or bad_bearer, never the presented token) and answers 401 with a
// Bearer challenge, as JSON under /api; 429 instead once its address has run out.
func (s *Service) unauthorized(c *gin.Context, reason string) {
	if s.lim != nil && !s.lim.ByAddress(c) {
		return
	}
	r := c.Request
	s.forwardedFor(r, reqctx.Log(c.Request.Context(), &s.logger).Warn().Str("reason", reason).Str("method", r.Method).Str("path", r.URL.Path)).
		Msg("unauthenticated request refused")
	challenge := "Bearer"
	if s.au != nil {
		challenge += ` resource_metadata="` + resourceMetadataURL(s.Scheme(r), r.Host) + `"`
		if reason == "bad_bearer" {
			challenge += `, error="invalid_token"`
		}
	}
	c.Header("WWW-Authenticate", challenge)
	if surface.IsAPI(c.Request.URL.Path) {
		reqctx.ErrorJSON(c, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	http.Error(c.Writer, "unauthorized", http.StatusUnauthorized)
	c.Abort()
}

// forwardedFor adds r's X-Forwarded-For to ev when a trusted proxy sent it.
func (s *Service) forwardedFor(r *http.Request, ev *zerolog.Event) *zerolog.Event {
	if ff := r.Header.Get("X-Forwarded-For"); ff != "" && s.TrustedPeer(r) {
		ev = ev.Str("forwarded_for", ff)
	}
	return ev
}

// TrustedPeer reports whether r's TCP peer is one of the trusted proxies.
func (s *Service) TrustedPeer(r *http.Request) bool { return surface.PeerIn(r, s.cfg.TrustedProxies) }

// Scheme is r's scheme: https over TLS or when a trusted proxy says X-Forwarded-Proto: https, else http.
func (s *Service) Scheme(r *http.Request) string {
	if r.TLS != nil || s.TrustedPeer(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return "https"
	}
	return "http"
}

// openPath reports whether r is on the surface service mode leaves open: the probes,
// the SEO pages, the sign-in routes, the OAuth routes (with GitHub sign-in), the session read
// and the board's files (/, and any file in the assets FS).
func (s *Service) openPath(r *http.Request) bool {
	p := r.URL.Path
	switch p {
	case "/auth/github/login", "/auth/github/callback", "/auth/logout":
		return true
	}
	if s.au != nil && surface.IsOAuth(p) {
		return true
	}
	if surface.OpenWebhook(r) {
		return true // signed with the webhook secret, which the webhook handler checks
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return surface.IsSEO(p) || surface.IsProbe(p) || p == "/api/v1/session" || p == "/" || s.assetPath(p)
}

// assetPath reports whether p names a regular file of the board's assets, outside the
// API, MCP, skill and metrics routes.
func (s *Service) assetPath(p string) bool {
	name := strings.TrimPrefix(p, "/")
	if s.assets == nil || surface.IsProtected(p) || !fs.ValidPath(name) || name == "." {
		return false
	}
	fi, err := fs.Stat(s.assets, name)
	return err == nil && fi.Mode().IsRegular()
}
