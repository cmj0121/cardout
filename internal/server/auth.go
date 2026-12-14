package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/github"

	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

// AuthConfig enables GitHub sign-in.
type AuthConfig struct {
	ClientID, ClientSecret string
	// CallbackURL is the canonical callback (http(s)://<loopback host:port>/auth/github/callback,
	// or <public-url>/auth/github/callback in service mode); its origin is the one origin sign-in runs on.
	CallbackURL string
	// Endpoint is GitHub's OAuth endpoint; zero uses github.com.
	Endpoint oauth2.Endpoint
}

const (
	sessionCookie = "cardout_session"
	stateCookie   = "cardout_oauth_state"
	sessionTTL    = 7 * 24 * time.Hour
	pendingTTL    = 10 * time.Minute
	pendingCap    = 256
	signInTimeout = 20 * time.Second
	actorKey      = "cardout.actor"
	callerKey     = "cardout.caller" // the person the request was authenticated as: a caller
	credKey       = "cardout.cred"   // the credential the request was authenticated by: "session", "bearer" or "agent"
)

var localActor = core.Actor{Kind: "human", Name: "local"}

// caller is the person a request was authenticated as. ID is their GitHub user id (0 when
// unknown, as for an account signed in before user ids were kept); Owner is the server's owner:
// the account with CARDOUT_OWNER verified, the static bearer token, or anyone outside service mode.
// Token is the agent token a request authenticated by one acts with, which limits it to the
// token's workspace, repositories and access; nil for anything else.
type caller struct {
	ID    int64
	Login string
	Owner bool
	Token *core.TokenAuth
}

var authNow = time.Now // the clock of pending logins

// boardSession reports whether c comes from a person on the board: a request authenticated by a
// session cookie, or, with no credential checked (local mode), a browser's, which carries an Origin
// that hostGuard has already pinned to the listener. A bearer or OAuth token, or a client without
// an Origin such as an agent's script, is not one.
func boardSession(c *gin.Context) bool {
	if v, ok := c.Get(credKey); ok {
		return v == "session"
	}
	return c.Request.Header.Get("Origin") != ""
}

// actor is the signed-in GitHub login the gate recorded for c, else local.
func actor(c *gin.Context) core.Actor {
	if v, ok := c.Get(actorKey); ok {
		return v.(core.Actor)
	}
	return localActor
}

type pendingLogin struct {
	verifier, next string
	at             time.Time
}

// auth runs GitHub sign-in; a nil *auth means sign-in is not configured.
type auth struct {
	cfg    oauth2.Config
	origin string                     // the callback URL's scheme://host
	owner  string                     // in service mode, the owner's email: who may sign in and whose sessions count
	scheme func(*http.Request) string // in service mode, the scheme a trusted proxy reports
	api    gitsrc.GitHubAPI
	st     store.Store
	logger zerolog.Logger
	// onSignIn runs after a sign-in stored the account's new token; nil does nothing.
	onSignIn func(ctx context.Context, login string)
	// selfServe is whether, in service mode, anyone may sign in to create a workspace.
	selfServe bool

	mu      sync.Mutex
	pending map[string]pendingLogin // state -> login in flight
}

func newAuth(cfg AuthConfig, api gitsrc.GitHubAPI, st store.Store, logger zerolog.Logger) *auth {
	u, err := url.Parse(cfg.CallbackURL)
	if err != nil {
		panic("server: invalid AuthConfig.CallbackURL")
	}
	ep := cfg.Endpoint
	if ep.AuthURL == "" {
		ep = github.Endpoint
	}
	return &auth{
		cfg: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     ep,
			RedirectURL:  cfg.CallbackURL,
			Scopes:       []string{"repo", "read:user", "user:email"},
		},
		origin:  origin(u.Scheme, u.Host),
		api:     api,
		st:      st,
		logger:  logger,
		pending: map[string]pendingLogin{},
	}
}

func registerAuth(r *gin.Engine, au *auth) {
	r.GET("/api/v1/session", au.session)
	if au == nil {
		return
	}
	r.GET("/auth/github/login", au.login)
	r.GET("/auth/github/callback", au.callback)
	r.POST("/auth/logout", au.logout)
}

// gate makes a /api/v1 write that carries an Origin (a browser) need a session and records
// its login as the actor; requests without Origin act as local. A request the service gate
// has already authenticated keeps its actor.
func (au *auth) gate(c *gin.Context) {
	r := c.Request
	if _, ok := c.Get(actorKey); ok {
		return
	}
	if au == nil || r.Method == http.MethodGet || r.Method == http.MethodHead || r.Header.Get("Origin") == "" {
		return
	}
	s, err := au.current(r)
	if err != nil {
		au.unauthorized(c, err)
		return
	}
	c.Set(actorKey, core.Actor{Kind: "human", Name: s.Login})
	c.Set(callerKey, au.caller(s))
	c.Set(credKey, "session")
}

// caller is the person session s belongs to.
func (au *auth) caller(s core.Session) caller {
	return caller{ID: s.UserID, Login: s.Login, Owner: au.isOwner(s)}
}

// isOwner reports whether s is the owner's: always outside service mode, else when it was
// admitted under the owner's email.
func (au *auth) isOwner(s core.Session) bool {
	return au.owner == "" || strings.EqualFold(s.OwnerEmail, au.owner)
}

// admits reports whether, in service mode, the account user (login) may sign in: when anyone
// may create a workspace, or when it is a member of one.
func (au *auth) admits(ctx context.Context, user int64, login string) (bool, error) {
	if au.selfServe {
		return true, nil
	}
	n, err := au.st.MemberOf(ctx, user, login)
	return n > 0, err
}

// current returns the session r's cookie names; with an owner set, a session neither admitted
// under the owner's email nor of an account the server admits (see admits) counts as none.
func (au *auth) current(r *http.Request) (core.Session, error) {
	ck, err := r.Cookie(sessionCookie)
	if err != nil || ck.Value == "" {
		return core.Session{}, &core.Error{Code: core.NotFound, Message: "no session"}
	}
	return au.lookup(r.Context(), ck.Value)
}

// lookup returns the live session of value, a cookie; with an owner
// set, one neither the owner's nor of an account the server admits counts as none, checked on
// every request, so a member removed from their last workspace is out at once.
func (au *auth) lookup(ctx context.Context, value string) (core.Session, error) {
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

// unauthorized answers 401 for a missing session and 500 for any other store failure.
func (au *auth) unauthorized(c *gin.Context, err error) {
	if core.CodeOf(err) == core.NotFound {
		errorJSON(c, http.StatusUnauthorized, "unauthorized", "sign in with GitHub")
		return
	}
	reqLog(c.Request.Context(), &au.logger).Error().Err(err).Str("path", c.Request.URL.Path).Msg("session lookup failed")
	errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
}

type sessionUser struct {
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl"`
}

func (au *auth) session(c *gin.Context) {
	out := gin.H{"authEnabled": au != nil, "user": nil}
	if au != nil {
		s, err := au.current(c.Request)
		if err == nil {
			out["user"] = sessionUser{Login: s.Login, Name: s.Name, AvatarURL: s.AvatarURL}
		} else if core.CodeOf(err) != core.NotFound {
			au.unauthorized(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, out)
}

func redirect(c *gin.Context, location string) {
	c.Header("Location", location)
	c.Status(http.StatusFound)
}

// requestScheme is r's scheme: https over TLS or, in service mode, when a trusted proxy says so.
func (au *auth) requestScheme(r *http.Request) string {
	if au.scheme != nil {
		return au.scheme(r)
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

// secure reports whether cookies set on r's response need the Secure flag.
func (au *auth) secure(r *http.Request) bool { return au.requestScheme(r) == "https" }

// origin is scheme://host, lowercased and without the scheme's default port.
func origin(scheme, host string) string {
	o := strings.ToLower(scheme + "://" + host)
	return strings.TrimSuffix(o, map[string]string{"http": ":80", "https": ":443"}[scheme])
}

// login starts a sign-in. A browser request another site started (Sec-Fetch-Site cross-site
// or same-site) is refused; on another origin of this server it opens the canonical origin's
// sign-in page, so the sign-in starts there same-origin.
func (au *auth) login(c *gin.Context) {
	r := c.Request
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		reqLog(c.Request.Context(), &au.logger).Warn().Str("sec_fetch_site", site).Str("reason", "state").Msg("github sign-in refused: cross-site login request")
		redirect(c, "/#/signin?error=state")
		return
	}
	if origin(au.requestScheme(r), r.Host) != au.origin {
		redirect(c, au.origin+"/#/signin?next="+url.QueryEscape(safeNext(c.Query("next"))))
		return
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	state := hex.EncodeToString(b)
	verifier := oauth2.GenerateVerifier()
	au.addPending(state, pendingLogin{verifier: verifier, next: safeNext(c.Query("next")), at: authNow()})
	http.SetCookie(c.Writer, &http.Cookie{
		Name: stateCookie, Value: state, Path: "/auth/github", MaxAge: int(pendingTTL / time.Second),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: au.secure(r),
	})
	redirect(c, au.cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)))
}

// safeNext keeps a board route (#/…, not the sign-in page) or an OAuth authorization request
// (/oauth/authorize?…) of printable ASCII, else #/board.
func safeNext(next string) string {
	if strings.HasPrefix(next, oauthAuthorizePath+"?") && len(next) <= 4096 && printable(next) {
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

func (au *auth) addPending(state string, p pendingLogin) {
	au.mu.Lock()
	defer au.mu.Unlock()
	var oldest string
	for s, q := range au.pending {
		if p.at.Sub(q.at) >= pendingTTL {
			delete(au.pending, s)
		} else if oldest == "" || q.at.Before(au.pending[oldest].at) {
			oldest = s
		}
	}
	if len(au.pending) >= pendingCap {
		delete(au.pending, oldest)
	}
	au.pending[state] = p
}

// take consumes the pending login of state; ok is false when there is none or it expired.
func (au *auth) take(state string) (pendingLogin, bool) {
	au.mu.Lock()
	defer au.mu.Unlock()
	p, ok := au.pending[state]
	delete(au.pending, state)
	return p, ok && authNow().Sub(p.at) < pendingTTL
}

func (au *auth) callback(c *gin.Context) {
	r := c.Request
	q := r.URL.Query()
	http.SetCookie(c.Writer, &http.Cookie{
		Name: stateCookie, Path: "/auth/github", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: au.secure(r),
	})
	fail := func(code string, ev *zerolog.Event, msg string) {
		ev.Str("reason", code).Msg("github sign-in failed: " + msg)
		redirect(c, "/#/signin?error="+code)
	}

	state := q.Get("state")
	ck, err := r.Cookie(stateCookie)
	cookieOK := err == nil && state != "" && subtle.ConstantTimeCompare([]byte(ck.Value), []byte(state)) == 1
	var p pendingLogin
	live := false
	if state != "" {
		p, live = au.take(state)
	}
	if e := q.Get("error"); e != "" {
		if e == "access_denied" {
			fail("denied", reqLog(c.Request.Context(), &au.logger).Warn(), "consent denied")
		} else {
			fail("exchange", reqLog(c.Request.Context(), &au.logger).Warn().Str("error", e), "github returned an error")
		}
		return
	}
	if !cookieOK || !live {
		fail("state", reqLog(c.Request.Context(), &au.logger).Warn().Bool("cookie", cookieOK).Bool("pending", live), "missing, mismatched, expired or reused state")
		return
	}

	stopCtx, stop := untilStop(r.Context())
	defer stop()
	ctx, cancel := context.WithTimeout(stopCtx, signInTimeout)
	defer cancel()
	tok, err := au.cfg.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(p.verifier))
	if err != nil {
		ev := reqLog(c.Request.Context(), &au.logger).Warn()
		if re, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
			if re.Response != nil {
				ev = ev.Int("status", re.Response.StatusCode)
			}
			ev = ev.Str("error", re.ErrorCode)
		} else {
			ev = ev.Err(err)
		}
		fail("exchange", ev, "code exchange failed")
		return
	}
	if au.api == nil {
		fail("profile", reqLog(c.Request.Context(), &au.logger).Warn(), "no GitHub API configured")
		return
	}
	u, err := au.api.User(ctx, tok.AccessToken)
	if err != nil {
		fail("profile", reqLog(c.Request.Context(), &au.logger).Warn().Err(err), "profile read failed")
		return
	}
	var ownerEmail string
	if au.owner != "" {
		emails, err := au.api.UserEmails(ctx, tok.AccessToken)
		if err != nil {
			fail("profile", reqLog(c.Request.Context(), &au.logger).Warn().Err(err), "email read failed")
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
				fail("profile", reqLog(c.Request.Context(), &au.logger).Error().Err(err), "membership read failed")
				return
			}
			if !ok {
				reqLog(c.Request.Context(), &au.logger).Warn().Str("login", u.Login).Str("reason", "member").Msg("github sign-in refused: neither the owner nor a member of any workspace")
				http.Error(c.Writer, "forbidden: this account is not a member of any workspace on this server", http.StatusForbidden)
				return
			}
		}
	}
	name := u.Name
	if name == "" {
		name = u.Login
	}
	cookie, err := au.st.SignIn(ctx, core.GitHubAccount{UserID: u.ID, Login: u.Login, Name: name, AvatarURL: u.AvatarURL, Token: tok.AccessToken,
		OwnerEmail: ownerEmail, RefreshToken: tok.RefreshToken, TokenExpiry: tok.Expiry, RefreshExpiry: repocreds.RefreshExpiry(tok, authNow())}, sessionTTL)
	if err != nil {
		fail("profile", reqLog(c.Request.Context(), &au.logger).Error().Err(err), "session not stored")
		return
	}
	if ownerEmail != "" {
		// The owner owns the default workspace whatever its member rows say; the row lists them.
		if err := au.st.EnsureOwner(ctx, core.DefaultWorkspace, u.ID, u.Login); err != nil {
			reqLog(c.Request.Context(), &au.logger).Error().Err(err).Str("login", u.Login).Msg("owner not recorded as a member of the default workspace")
		}
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name: sessionCookie, Value: cookie, Path: "/", MaxAge: int(sessionTTL / time.Second),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: au.secure(r),
	})
	reqLog(c.Request.Context(), &au.logger).Info().Str("login", u.Login).Msg("github sign-in")
	if au.onSignIn != nil {
		au.onSignIn(ctx, u.Login)
	}
	redirect(c, nextURL(p.next))
}

// refresh trades a GitHub App user token's refresh token for a new token and refresh token
// (POST /login/oauth/access_token, grant_type=refresh_token).
func (au *auth) refresh(ctx context.Context, refreshToken string) (*oauth2.Token, error) {
	return au.cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken}).Token()
}

// logout ends the session ({"forgetToken": true} also forgets the GitHub account); it needs
// an Origin, which hostGuard has checked is this server's.
func (au *auth) logout(c *gin.Context) {
	if c.Request.Header.Get("Origin") == "" {
		errorJSON(c, http.StatusForbidden, "forbidden", "a same-origin Origin header is required")
		return
	}
	var in struct {
		ForgetToken bool `json:"forgetToken"`
	}
	b, err := readBody(c)
	if err != nil {
		errorJSON(c, http.StatusBadRequest, string(core.Invalid), "invalid request body")
		return
	}
	if len(bytes.TrimSpace(b)) > 0 {
		c.Request.Body = io.NopCloser(bytes.NewReader(b))
		if err := bind(c, &in); err != nil {
			errorJSON(c, http.StatusBadRequest, string(core.Invalid), err.Error())
			return
		}
	}
	if ck, err := c.Request.Cookie(sessionCookie); err == nil && ck.Value != "" {
		if err := au.st.SignOut(c.Request.Context(), ck.Value, in.ForgetToken); err != nil {
			reqLog(c.Request.Context(), &au.logger).Error().Err(err).Msg("sign-out failed")
			errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
			return
		}
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: au.secure(c.Request),
	})
	c.Status(http.StatusNoContent)
}
