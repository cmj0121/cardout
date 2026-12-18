// Package auth decides who a request comes from: GitHub sign-in and its sessions, the OAuth server
// agents sign in through, the service-mode gate, and what an agent token reaches.
package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/github"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

// Config enables GitHub sign-in.
type Config struct {
	ClientID, ClientSecret string
	// CallbackURL is the canonical callback (http(s)://<loopback host:port>/auth/github/callback,
	// or <public-url>/auth/github/callback in service mode); its origin is the one origin sign-in runs on.
	CallbackURL string
	// Endpoint is GitHub's OAuth endpoint; zero uses github.com.
	Endpoint oauth2.Endpoint
	// RepoScope is the repository scope sign-in asks GitHub for, repo or public_repo; empty is repo.
	// With public_repo a sign-in token reaches no private repository.
	RepoScope string
}

const (
	// SessionCookie is the name of the cookie that carries a board session over plain http.
	SessionCookie = "cardout_session"
	// SecureSessionCookie is its name over https: the __Host- prefix makes the browser take it
	// only Secure, for path / and without a Domain, so neither a sibling host nor a plain-http
	// response can plant or overwrite it.
	SecureSessionCookie = "__Host-" + SessionCookie
	stateCookie         = "cardout_oauth_state"
	secureStateCookie   = "__Host-" + stateCookie
	sessionTTL          = 7 * 24 * time.Hour
	pendingTTL          = 10 * time.Minute
	// pendingCap bounds the logins in flight, pendingPerAddress those of one client address: an
	// address past its share drops its own oldest, and past pendingCap a new login is refused, so
	// nobody's login in flight is evicted by another address's.
	pendingCap        = 2048
	pendingPerAddress = 4
	signInTimeout     = 20 * time.Second
)

var authNow = time.Now // the clock of pending logins

type pendingLogin struct {
	verifier, next string
	addr           string // the client address that started it
	at             time.Time
}

// SignIn runs GitHub sign-in; a nil *SignIn means sign-in is not configured.
type SignIn struct {
	cfg    oauth2.Config
	origin string                     // the callback URL's scheme://host
	owner  string                     // in service mode, the owner's email: who may sign in and whose sessions count
	scheme func(*http.Request) string // in service mode, the scheme a trusted proxy reports
	addr   func(*http.Request) string // the client address a login in flight counts against
	// httpsOnly is whether, in service mode, the public URL is https: cookies are then Secure on
	// every request, as the browser is on it.
	httpsOnly bool
	api       gitsrc.GitHubAPI
	st        store.Store
	logger    zerolog.Logger
	// onSignIn runs after a sign-in stored the account's new token; nil does nothing.
	onSignIn func(ctx context.Context, login string)
	// selfServe is whether, in service mode, anyone may sign in to create a workspace.
	selfServe bool
	service   bool    // in service mode, the only one whose session read names an admin
	admins    *Admins // nil lists none
	alerts    *adminalert.Notifier
	review    *RepoReview // whose repositories the session read says will wait; nil for nobody's
	// requireSession is whether, outside service mode, every API request needs a session.
	requireSession bool

	mu      sync.Mutex
	pending map[string]pendingLogin // state -> login in flight
}

// NewSignIn runs GitHub sign-in with cfg, reading profiles through api and keeping sessions in st.
func NewSignIn(cfg Config, api gitsrc.GitHubAPI, st store.Store, logger zerolog.Logger) *SignIn {
	u, err := url.Parse(cfg.CallbackURL)
	if err != nil {
		panic("auth: invalid Config.CallbackURL")
	}
	ep := cfg.Endpoint
	if ep.AuthURL == "" {
		ep = github.Endpoint
	}
	repoScope := cfg.RepoScope
	if repoScope == "" {
		repoScope = "repo"
	}
	return &SignIn{
		cfg: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     ep,
			RedirectURL:  cfg.CallbackURL,
			Scopes:       []string{repoScope, "read:user", "user:email"},
		},
		origin:  origin(u.Scheme, u.Host),
		api:     api,
		st:      st,
		logger:  logger,
		pending: map[string]pendingLogin{},
	}
}

// SelfServe sets whether, in service mode, anyone may sign in to create a workspace.
func (au *SignIn) SelfServe(on bool) { au.selfServe = on }

// AdmitAdmins makes a the CardOut admins: in service mode they may sign in as members of no workspace.
func (au *SignIn) AdmitAdmins(a *Admins) { au.admins = a }

// Alert makes sign-in tell the admins of a new user and of an admin's sign-in through n.
func (au *SignIn) Alert(n *adminalert.Notifier) { au.alerts = n }

// Review makes the session read say whether r holds the repositories the caller adds for review.
func (au *SignIn) Review(r *RepoReview) { au.review = r }

// RequireSession sets whether, outside service mode, every /api/v1 request needs a session: on,
// a local request without one, read or write, answers 401 instead of acting as local.
func (au *SignIn) RequireSession(on bool) { au.requireSession = on }

// OnSignIn makes fn run after each sign-in stored the account's new token.
func (au *SignIn) OnSignIn(fn func(ctx context.Context, login string)) { au.onSignIn = fn }

// AddressBy makes fn name the client address of a request, which its logins in flight count
// against; without it the TCP peer's.
func (au *SignIn) AddressBy(fn func(*http.Request) string) { au.addr = fn }

// clientAddress is the address r's logins in flight count against.
func (au *SignIn) clientAddress(r *http.Request) string {
	if au.addr != nil {
		return au.addr(r)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ClientID is the OAuth client ID sign-in uses.
func (au *SignIn) ClientID() string { return au.cfg.ClientID }

// Register serves the session read and, with sign-in configured (au not nil), its routes.
func Register(r *gin.Engine, au *SignIn) {
	r.GET("/api/v1/session", au.session)
	if au == nil {
		return
	}
	r.GET("/auth/github/login", au.login)
	r.GET("/auth/github/callback", au.callback)
	r.POST("/auth/logout", au.logout)
}

// Gate makes a /api/v1 write that carries an Origin (a browser) need a session and records
// its login as the actor; requests without Origin act as local. With RequireSession every
// request needs one. A request the service gate has already authenticated keeps its actor.
func (au *SignIn) Gate(c *gin.Context) {
	r := c.Request
	if reqctx.Authenticated(c) || au == nil {
		return
	}
	if !au.requireSession && (r.Method == http.MethodGet || r.Method == http.MethodHead || r.Header.Get("Origin") == "") {
		return
	}
	s, err := au.Current(r)
	if err != nil {
		au.Unauthorized(c, err)
		return
	}
	reqctx.Authenticate(c, core.Actor{Kind: "human", Name: s.Login}, au.Caller(s), reqctx.CredSession)
}

// Caller is the person session s belongs to.
func (au *SignIn) Caller(s core.Session) reqctx.Caller {
	return reqctx.Caller{ID: s.UserID, Login: s.Login, Owner: au.isOwner(s)}
}

// isOwner reports whether s is the owner's: always outside service mode, else when it was
// admitted under the owner's email.
func (au *SignIn) isOwner(s core.Session) bool {
	return au.owner == "" || strings.EqualFold(s.OwnerEmail, au.owner)
}

// admits reports whether, in service mode, the account user (login) may sign in: when anyone
// may create a workspace, when it is a listed CardOut admin, or when it is a member of a
// workspace. An admin reaches no workspace by it.
func (au *SignIn) admits(ctx context.Context, user int64, login string) (bool, error) {
	if au.selfServe || au.admins.Is(reqctx.Caller{ID: user, Login: login}) {
		return true, nil
	}
	n, err := au.st.MemberOf(ctx, user, login)
	return n > 0, err
}

// MayDeactivate fails with Conflict when user may not be deactivated: a CardOut admin, the
// server's owner, or anyone while no sign-in has told yet who the configured owner is.
func (au *SignIn) MayDeactivate(ctx context.Context, user int64) error {
	if au.admins.Is(reqctx.Caller{ID: user}) {
		return core.Errorf(core.Conflict, "a CardOut admin cannot be deactivated: take them off CARDOUT_ADMINS first")
	}
	if au.owner == "" {
		return nil
	}
	owners, err := au.st.OwnerUsers(ctx, au.owner)
	switch {
	case err != nil:
		return err
	case len(owners) == 0:
		return core.Errorf(core.Conflict, "the owner must sign in once first")
	case slices.Contains(owners, user):
		return core.Errorf(core.Conflict, "the server's owner cannot be deactivated")
	}
	return nil
}

// Protected returns a check, for a whole list of users, of who may never be deactivated: the
// CardOut admins and the server's owner, when a sign-in has told who that is.
func (au *SignIn) Protected(ctx context.Context) (func(user int64) bool, error) {
	var owners []int64
	if au.owner != "" {
		var err error
		if owners, err = au.st.OwnerUsers(ctx, au.owner); err != nil {
			return nil, err
		}
	}
	return func(user int64) bool {
		return au.admins.Is(reqctx.Caller{ID: user}) || slices.Contains(owners, user)
	}, nil
}

// Current returns the session r's cookie names; with an owner set, a session neither admitted
// under the owner's email nor of an account the server admits (see admits) counts as none.
func (au *SignIn) Current(r *http.Request) (core.Session, error) {
	v := au.SessionValue(r)
	if v == "" {
		return core.Session{}, &core.Error{Code: core.NotFound, Message: "no session"}
	}
	return au.Lookup(r.Context(), v)
}

// Lookup returns the live session of value, a cookie; with an owner
// set, one neither the owner's nor of an account the server admits counts as none, checked on
// every request, so a member removed from their last workspace is out at once unless they are an admin.
func (au *SignIn) Lookup(ctx context.Context, value string) (core.Session, error) {
	s, err := au.st.Session(ctx, value)
	if err != nil || au.isOwner(s) {
		return s, err
	}
	ok, err := au.admits(ctx, s.UserID, s.Login)
	if err != nil {
		return core.Session{}, err
	}
	if !ok {
		return core.Session{}, &core.Error{Code: core.NotFound, Message: "not a member of any workspace"}
	}
	return s, nil
}

// Unauthorized answers 401 for a missing session and 500 for any other store failure.
func (au *SignIn) Unauthorized(c *gin.Context, err error) {
	if core.CodeOf(err) == core.NotFound {
		reqctx.ErrorJSON(c, http.StatusUnauthorized, "unauthorized", "sign in with GitHub")
		return
	}
	reqctx.Log(c.Request.Context(), &au.logger).Error().Err(err).Str("path", c.Request.URL.Path).Msg("session lookup failed")
	reqctx.ErrorJSON(c, http.StatusInternalServerError, "internal", "internal error")
}

type sessionUser struct {
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl"`
	Admin     bool   `json:"admin"` // a CardOut admin; always false outside service mode
}

func (au *SignIn) session(c *gin.Context) {
	out := gin.H{"authEnabled": au != nil, "user": nil}
	if au != nil {
		s, err := au.Current(c.Request)
		if err == nil {
			who := au.Caller(s)
			out["user"] = sessionUser{Login: s.Login, Name: s.Name, AvatarURL: s.AvatarURL, Admin: au.service && au.admins.Is(who)}
			// the service gate lets this route through unauthenticated, so the request carries no caller
			if au.review.needs(who, reqctx.CredSession) {
				out["repoReview"] = true
			}
		} else if core.CodeOf(err) != core.NotFound {
			au.Unauthorized(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, out)
}

// requestScheme is r's scheme: https over TLS or, in service mode, when a trusted proxy says so.
func (au *SignIn) requestScheme(r *http.Request) string {
	if au.scheme != nil {
		return au.scheme(r)
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

// secure reports whether cookies set on r's response need the Secure flag (and the __Host- name):
// over https, and in service mode with an https public URL whatever r's scheme seems.
func (au *SignIn) secure(r *http.Request) bool { return au.httpsOnly || au.requestScheme(r) == "https" }

// sessionCookie is a session cookie for r's response, its name and path as r's scheme needs:
// __Host- prefixed and Secure over https, else plain. A cookie of the other name is not read, so
// a session set before a change of scheme just signs in again.
func (au *SignIn) sessionCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	ck := &http.Cookie{Name: SessionCookie, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode}
	if au.secure(r) {
		ck.Name, ck.Secure = SecureSessionCookie, true
	}
	return ck
}

// stateCookieFor is the state cookie of a sign-in for r's response: __Host- prefixed, Secure and
// for path / over https (the prefix needs path /), else plain and only for the sign-in routes.
func (au *SignIn) stateCookieFor(r *http.Request, value string, maxAge int) *http.Cookie {
	ck := &http.Cookie{Name: stateCookie, Value: value, Path: "/auth/github", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode}
	if au.secure(r) {
		ck.Name, ck.Path, ck.Secure = secureStateCookie, "/", true
	}
	return ck
}

// SessionValue is the session cookie r carries under the name r's scheme uses; "" for none (and
// for a nil au).
func (au *SignIn) SessionValue(r *http.Request) string {
	if au == nil {
		return ""
	}
	name := SessionCookie
	if au.secure(r) {
		name = SecureSessionCookie
	}
	ck, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return ck.Value
}

// origin is scheme://host, lowercased and without the scheme's default port.
func origin(scheme, host string) string {
	o := strings.ToLower(scheme + "://" + host)
	return strings.TrimSuffix(o, map[string]string{"http": ":80", "https": ":443"}[scheme])
}

// login starts a sign-in. A browser request another site started (Sec-Fetch-Site cross-site
// or same-site) is refused; on another origin of this server it opens the canonical origin's
// sign-in page, so the sign-in starts there same-origin.
func (au *SignIn) login(c *gin.Context) {
	r := c.Request
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		reqctx.Log(c.Request.Context(), &au.logger).Warn().Str("sec_fetch_site", site).Str("reason", "state").Msg("github sign-in refused: cross-site login request")
		reqctx.Redirect(c, "/#/signin?error=state")
		return
	}
	if origin(au.requestScheme(r), r.Host) != au.origin {
		reqctx.Redirect(c, au.origin+"/#/signin?next="+url.QueryEscape(safeNext(c.Query("next"))))
		return
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	state := hex.EncodeToString(b)
	verifier := oauth2.GenerateVerifier()
	if !au.addPending(state, pendingLogin{verifier: verifier, next: safeNext(c.Query("next")), addr: au.clientAddress(r), at: authNow()}) {
		reqctx.Log(c.Request.Context(), &au.logger).Warn().Str("reason", "busy").Msg("github sign-in refused: too many sign-ins in flight")
		reqctx.Redirect(c, "/#/signin?error=failed")
		return
	}
	http.SetCookie(c.Writer, au.stateCookieFor(r, state, int(pendingTTL/time.Second)))
	reqctx.Redirect(c, au.cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)))
}

// safeNext keeps a board route (#/…, not the sign-in page) or an OAuth authorization request
// (/oauth/authorize?…) of printable ASCII, else #/board.
func safeNext(next string) string {
	if strings.HasPrefix(next, surface.OAuthAuthorize+"?") && len(next) <= 4096 && printable(next) {
		return next
	}
	if len(next) > 512 || !strings.HasPrefix(next, "#/") || next == "#/signin" ||
		strings.HasPrefix(next, "#/signin?") || strings.HasPrefix(next, "#/signin/") {
		return "#/board"
	}
	if !printable(next) {
		return "#/board"
	}
	return next
}

// maxLogValue is how much of a value a client chose logSafe keeps.
const maxLogValue = 64

// logSafe is s, a value a client chose, fit for a log line: only [A-Za-z0-9_.-] kept, at most
// maxLogValue of them, with "..." marking a cut.
func logSafe(s string) string {
	var b strings.Builder
	for _, ch := range []byte(s) {
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '.' || ch == '-' {
			if b.Len() == maxLogValue {
				return b.String() + "..."
			}
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// printable reports whether s is printable ASCII without spaces.
func printable(s string) bool {
	for _, ch := range []byte(s) {
		if ch <= 0x20 || ch >= 0x7f {
			return false
		}
	}
	return true
}

// nextURL is the path a finished sign-in goes to: a board route under /, or the OAuth request itself.
func nextURL(next string) string {
	if strings.HasPrefix(next, "/") {
		return next
	}
	return "/" + next
}

// addPending keeps p as the login in flight of state, after dropping the expired ones. Past
// pendingPerAddress logins of p's address it drops that address's oldest; false, keeping nothing,
// when pendingCap logins are in flight.
func (au *SignIn) addPending(state string, p pendingLogin) bool {
	au.mu.Lock()
	defer au.mu.Unlock()
	var oldest string
	mine := 0
	for s, q := range au.pending {
		switch {
		case p.at.Sub(q.at) >= pendingTTL:
			delete(au.pending, s)
		case q.addr == p.addr:
			mine++
			if oldest == "" || q.at.Before(au.pending[oldest].at) {
				oldest = s
			}
		}
	}
	if mine >= pendingPerAddress {
		delete(au.pending, oldest)
	} else if len(au.pending) >= pendingCap {
		return false
	}
	au.pending[state] = p
	return true
}

// take consumes the pending login of state; ok is false when there is none or it expired.
func (au *SignIn) take(state string) (pendingLogin, bool) {
	au.mu.Lock()
	defer au.mu.Unlock()
	p, ok := au.pending[state]
	delete(au.pending, state)
	return p, ok && authNow().Sub(p.at) < pendingTTL
}

func (au *SignIn) callback(c *gin.Context) {
	r := c.Request
	q := r.URL.Query()
	http.SetCookie(c.Writer, au.stateCookieFor(r, "", -1))
	fail := func(code string, ev *zerolog.Event, msg string) {
		ev.Str("reason", code).Msg("github sign-in failed: " + msg)
		reqctx.Redirect(c, "/#/signin?error="+code)
	}

	state := q.Get("state")
	ck, err := r.Cookie(au.stateCookieFor(r, "", 0).Name)
	cookieOK := err == nil && state != "" && subtle.ConstantTimeCompare([]byte(ck.Value), []byte(state)) == 1
	var p pendingLogin
	live := false
	if state != "" {
		p, live = au.take(state)
	}
	if e := q.Get("error"); e != "" {
		if e == "access_denied" {
			fail("denied", reqctx.Log(c.Request.Context(), &au.logger).Warn(), "consent denied")
		} else {
			fail("exchange", reqctx.Log(c.Request.Context(), &au.logger).Warn().Str("error", logSafe(e)), "github returned an error")
		}
		return
	}
	if !cookieOK || !live {
		fail("state", reqctx.Log(c.Request.Context(), &au.logger).Warn().Bool("cookie", cookieOK).Bool("pending", live), "missing, mismatched, expired or reused state")
		return
	}

	stopCtx, stop := reqctx.UntilStop(r.Context())
	defer stop()
	ctx, cancel := context.WithTimeout(stopCtx, signInTimeout)
	defer cancel()
	tok, err := au.cfg.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(p.verifier))
	if err != nil {
		ev := reqctx.Log(c.Request.Context(), &au.logger).Warn()
		if re, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
			if re.Response != nil {
				ev = ev.Int("status", re.Response.StatusCode)
			}
			ev = ev.Str("error", logSafe(re.ErrorCode))
		} else {
			ev = ev.Err(err)
		}
		fail("exchange", ev, "code exchange failed")
		return
	}
	if au.api == nil {
		fail("profile", reqctx.Log(c.Request.Context(), &au.logger).Warn(), "no GitHub API configured")
		return
	}
	u, err := au.api.User(ctx, tok.AccessToken)
	if err != nil {
		fail("profile", reqctx.Log(c.Request.Context(), &au.logger).Warn().Err(err), "profile read failed")
		return
	}
	deactivated := func() {
		fail("deactivated", reqctx.Log(c.Request.Context(), &au.logger).Warn().Str("login", u.Login), "the user is deactivated")
	}
	// Before the membership check, so a deactivated user learns why, whatever they are a member of.
	user, err := au.st.UserState(ctx, u.ID, u.Login)
	if err != nil {
		fail("profile", reqctx.Log(c.Request.Context(), &au.logger).Error().Err(err), "user state read failed")
		return
	}
	if user.Deactivated {
		deactivated()
		return
	}
	// Before the membership check too, which lets the admins this pins in.
	if _, err := au.admins.SignedIn(ctx, u.ID, u.Login); err != nil {
		fail("profile", reqctx.Log(c.Request.Context(), &au.logger).Error().Err(err), "admin pin not stored")
		return
	}
	var ownerEmail string
	if au.owner != "" {
		emails, err := au.api.UserEmails(ctx, tok.AccessToken)
		if err != nil {
			fail("profile", reqctx.Log(c.Request.Context(), &au.logger).Warn().Err(err), "email read failed")
			return
		}
		for _, e := range emails {
			if e.Verified && strings.EqualFold(e.Email, au.owner) {
				ownerEmail = e.Email
				break
			}
		}
		if ownerEmail == "" {
			ok, err := au.admits(ctx, u.ID, u.Login)
			if err != nil {
				fail("profile", reqctx.Log(c.Request.Context(), &au.logger).Error().Err(err), "membership read failed")
				return
			}
			if !ok {
				reqctx.Log(c.Request.Context(), &au.logger).Warn().Str("login", u.Login).Str("reason", "member").Msg("github sign-in refused: not the owner, an admin or a member of any workspace")
				http.Error(c.Writer, "forbidden: this account is not a member of any workspace on this server", http.StatusForbidden)
				return
			}
		}
	}
	name := u.Name
	if name == "" {
		name = u.Login
	}
	cookie, first, err := au.st.SignInNew(ctx, core.GitHubAccount{UserID: u.ID, Login: u.Login, Name: name, AvatarURL: u.AvatarURL, Token: tok.AccessToken,
		OwnerEmail: ownerEmail, RefreshToken: tok.RefreshToken, TokenExpiry: tok.Expiry, RefreshExpiry: repocreds.RefreshExpiry(tok, authNow())}, sessionTTL)
	if core.CodeOf(err) == core.Forbidden { // deactivated since the state was read
		deactivated()
		return
	}
	if err != nil {
		fail("profile", reqctx.Log(c.Request.Context(), &au.logger).Error().Err(err), "session not stored")
		return
	}
	if ownerEmail != "" {
		// The owner owns the default workspace whatever its member rows say; the row lists them.
		if err := au.st.EnsureOwner(ctx, core.DefaultWorkspace, u.ID, u.Login); err != nil {
			reqctx.Log(c.Request.Context(), &au.logger).Error().Err(err).Str("login", u.Login).Msg("owner not recorded as a member of the default workspace")
		}
	}
	http.SetCookie(c.Writer, au.sessionCookie(r, cookie, int(sessionTTL/time.Second)))
	reqctx.Log(c.Request.Context(), &au.logger).Info().Str("login", u.Login).Msg("github sign-in")
	if first {
		au.alerts.Send(adminalert.Event{Kind: adminalert.UserNew, Items: []string{u.Login}})
	}
	if au.admins.Is(reqctx.Caller{ID: u.ID, Login: u.Login, Owner: ownerEmail != ""}) {
		au.alerts.Send(adminalert.Event{Kind: adminalert.AdminSignIn, Items: []string{u.Login}})
	}
	if au.onSignIn != nil {
		au.onSignIn(ctx, u.Login)
	}
	reqctx.Redirect(c, nextURL(p.next))
}

// Refresh trades a GitHub App user token's refresh token for a new token and refresh token
// (POST /login/oauth/access_token, grant_type=refresh_token).
func (au *SignIn) Refresh(ctx context.Context, refreshToken string) (*oauth2.Token, error) {
	return au.cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken}).Token()
}

// logout ends the session ({"forgetToken": true} also forgets the GitHub account); it needs
// an Origin, which the host guard has checked is this server's.
func (au *SignIn) logout(c *gin.Context) {
	if c.Request.Header.Get("Origin") == "" {
		reqctx.ErrorJSON(c, http.StatusForbidden, "forbidden", "a same-origin Origin header is required")
		return
	}
	var in struct {
		ForgetToken bool `json:"forgetToken"`
	}
	b, err := reqctx.ReadBody(c)
	if err != nil {
		reqctx.ErrorJSON(c, http.StatusBadRequest, string(core.Invalid), "invalid request body")
		return
	}
	if len(bytes.TrimSpace(b)) > 0 {
		c.Request.Body = io.NopCloser(bytes.NewReader(b))
		if err := reqctx.Bind(c, &in); err != nil {
			reqctx.ErrorJSON(c, http.StatusBadRequest, string(core.Invalid), err.Error())
			return
		}
	}
	if v := au.SessionValue(c.Request); v != "" {
		if err := au.st.SignOut(c.Request.Context(), v, in.ForgetToken); err != nil {
			reqctx.Log(c.Request.Context(), &au.logger).Error().Err(err).Msg("sign-out failed")
			reqctx.ErrorJSON(c, http.StatusInternalServerError, "internal", "internal error")
			return
		}
	}
	http.SetCookie(c.Writer, au.sessionCookie(c.Request, "", -1))
	c.Status(http.StatusNoContent)
}
