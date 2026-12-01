package server

// OAuth sign-in for MCP clients in service mode, after the MCP authorization spec: CardOut is
// both the protected resource (/mcp) and its authorization server. A client finds the server
// from the 401's resource_metadata (RFC 9728) and its metadata (RFC 8414), registers a loopback
// redirect (RFC 7591), sends the owner through /oauth/authorize (GitHub sign-in when there is no
// session, then a consent page) with PKCE S256, and trades the code at /oauth/token for an
// access token. The token is an agent token of the owner (for the default workspace, every
// repository, write access), never a session, so the database keeps only its hash.
//
// Registration is stateless: every client is public and may only redirect to loopback, so the
// code can reach only a program on the owner's own machine, and PKCE binds it to the client that
// asked. Codes live in memory for oauthCodeTTL and are used once.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
)

const (
	prmPath            = "/.well-known/oauth-protected-resource"
	asMetadataPath     = "/.well-known/oauth-authorization-server"
	oauthAuthorizePath = "/oauth/authorize"
	oauthTokenPath     = "/oauth/token"
	oauthRegisterPath  = "/oauth/register"
	oauthCodeTTL       = 5 * time.Minute
	oauthTokenTTL      = 30 * 24 * time.Hour
	oauthCodeCap       = 256
	oauthFormMax       = 16 << 10
)

// oauthPath reports whether p is one of the OAuth routes service mode leaves open.
func oauthPath(p string) bool {
	switch p {
	case prmPath, prmPath + "/mcp", asMetadataPath, oauthAuthorizePath, oauthTokenPath, oauthRegisterPath:
		return true
	}
	return false
}

// oauthGrant is what an authorization code stands for until it is traded.
type oauthGrant struct {
	clientID, redirectURI, challenge string
	login, ownerEmail                string
	user                             int64
	at                               time.Time
}

type oauthServer struct {
	au     *auth
	scheme func(*http.Request) string // the scheme a trusted proxy reports
	logger zerolog.Logger

	mu    sync.Mutex
	codes map[string]oauthGrant // hex SHA-256 of the code -> grant
}

func newOAuth(au *auth, scheme func(*http.Request) string, logger zerolog.Logger) *oauthServer {
	return &oauthServer{au: au, scheme: scheme, logger: logger, codes: map[string]oauthGrant{}}
}

func registerOAuth(r *gin.Engine, o *oauthServer) {
	r.GET(prmPath, o.protectedResource)
	r.GET(prmPath+"/mcp", o.protectedResource)
	r.GET(asMetadataPath, o.metadata)
	r.POST(oauthRegisterPath, o.register)
	r.GET(oauthAuthorizePath, o.authorize)
	r.POST(oauthAuthorizePath, o.decide)
	r.POST(oauthTokenPath, o.token)
}

// resourceMetadataURL is where a client reached on r's host reads the protected-resource metadata.
func resourceMetadataURL(scheme, host string) string { return origin(scheme, host) + prmPath }

// protectedResource names /mcp on the host the client used, and the canonical origin as its
// authorization server, so the browser part of sign-in runs where the session cookie lives.
func (o *oauthServer) protectedResource(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"resource":                 origin(o.scheme(c.Request), c.Request.Host) + "/mcp",
		"authorization_servers":    []string{o.au.origin},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "CardOut",
	})
}

func (o *oauthServer) metadata(c *gin.Context) {
	iss := o.au.origin
	c.JSON(http.StatusOK, gin.H{
		"issuer":                                         iss,
		"authorization_endpoint":                         iss + oauthAuthorizePath,
		"token_endpoint":                                 iss + oauthTokenPath,
		"registration_endpoint":                          iss + oauthRegisterPath,
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"authorization_response_iss_parameter_supported": true,
	})
}

// oauthError answers an RFC 6749 error object.
func oauthError(c *gin.Context, status int, code, desc string) {
	c.Header("Cache-Control", "no-store")
	c.AbortWithStatusJSON(status, gin.H{"error": code, "error_description": desc})
}

// loopbackRedirect reports whether raw is an http redirect to this machine: localhost,
// 127.0.0.1 or [::1] on any port, without credentials or a fragment.
func loopbackRedirect(raw string) bool {
	if len(raw) > 512 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// register is dynamic client registration for public clients with loopback redirects.
func (o *oauthServer) register(c *gin.Context) {
	b, err := readBody(c)
	if err != nil {
		oauthError(c, http.StatusBadRequest, "invalid_client_metadata", "unreadable request body")
		return
	}
	var in struct {
		RedirectURIs            []string `json:"redirect_uris"`
		ClientName              string   `json:"client_name"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		oauthError(c, http.StatusBadRequest, "invalid_client_metadata", "the body must be a JSON object")
		return
	}
	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > 8 {
		oauthError(c, http.StatusBadRequest, "invalid_redirect_uri", "name one to eight redirect URIs")
		return
	}
	for _, u := range in.RedirectURIs {
		if !loopbackRedirect(u) {
			oauthError(c, http.StatusBadRequest, "invalid_redirect_uri", "only http loopback redirect URIs are allowed")
			return
		}
	}
	if m := in.TokenEndpointAuthMethod; m != "" && m != "none" {
		oauthError(c, http.StatusBadRequest, "invalid_client_metadata", "only public clients (token_endpoint_auth_method none) are supported")
		return
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id) // crypto/rand.Read never returns an error
	name := in.ClientName
	if len(name) > 128 {
		name = name[:128]
	}
	o.logger.Info().Str("client_name", name).Msg("oauth client registered")
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, gin.H{
		"client_id":                  "cardout-" + hex.EncodeToString(id),
		"client_id_issued_at":        authNow().Unix(),
		"client_name":                name,
		"redirect_uris":              in.RedirectURIs,
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code"},
		"response_types":             []string{"code"},
	})
}

// authzRequest is a parsed authorization request.
type authzRequest struct {
	ClientID, RedirectURI, Challenge, State, Resource string
}

// validChallenge reports whether s is a PKCE challenge or verifier: 43 to 128 unreserved characters.
func validChallenge(s string) bool {
	if len(s) < 43 || len(s) > 128 {
		return false
	}
	for _, ch := range []byte(s) {
		if (ch < 'A' || ch > 'Z') && (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && strings.IndexByte("-._~", ch) < 0 {
			return false
		}
	}
	return true
}

// parseAuthz reads an authorization request. A request without a usable client or loopback
// redirect is answered on this server (redirectable false); any later fault goes back to the client.
func parseAuthz(v url.Values) (req authzRequest, errCode string, redirectable bool) {
	req = authzRequest{
		ClientID: v.Get("client_id"), RedirectURI: v.Get("redirect_uri"),
		Challenge: v.Get("code_challenge"), State: v.Get("state"), Resource: v.Get("resource"),
	}
	if req.ClientID == "" || len(req.ClientID) > 128 || !loopbackRedirect(req.RedirectURI) {
		return req, "invalid_request", false
	}
	switch {
	case v.Get("response_type") != "code":
		return req, "unsupported_response_type", true
	case v.Get("code_challenge_method") != "S256" || !validChallenge(req.Challenge):
		return req, "invalid_request", true
	case len(req.State) > 512 || len(req.Resource) > 512:
		return req, "invalid_request", true
	}
	return req, "", true
}

// back redirects the browser to the client's redirect URI with params, state and iss.
func (o *oauthServer) back(c *gin.Context, req authzRequest, params map[string]string) {
	u, _ := url.Parse(req.RedirectURI) // loopbackRedirect parsed it
	q := u.Query()
	for k, v := range params {
		q.Set(k, v)
	}
	if req.State != "" {
		q.Set("state", req.State)
	}
	q.Set("iss", o.au.origin)
	u.RawQuery = q.Encode()
	c.Header("Cache-Control", "no-store")
	c.Header("Location", u.String())
	c.Status(http.StatusSeeOther)
}

func oauthPage(c *gin.Context, status int, msg string) {
	c.Header("Cache-Control", "no-store")
	c.Status(status)
	c.Header("Content-Type", "text/html; charset=utf-8")
	// The status is already sent and the template is fixed, so a failure is a client that
	// left mid-page, with no one left to tell.
	_ = consentPage.Execute(c.Writer, consentData{Error: msg})
	c.Abort()
}

// owner is the session r carries; ok is false without one. err is a store failure. A member's
// session that is not the owner's answers errNotOwner.
func (o *oauthServer) owner(r *http.Request) (s store.Session, ok bool, err error) {
	s, err = o.au.current(r)
	if store.CodeOf(err) == store.NotFound {
		return store.Session{}, false, nil
	}
	if err == nil && !o.au.isOwner(s) {
		return store.Session{}, false, errNotOwner
	}
	return s, err == nil, err
}

// errNotOwner is a signed-in member who is not the server's owner asking for an OAuth token.
var errNotOwner = errors.New("not the owner")

// ownerFailed answers a failed owner lookup: 403 for a member who is not the owner, else 500.
func (o *oauthServer) ownerFailed(c *gin.Context, err error) {
	if errors.Is(err, errNotOwner) {
		oauthPage(c, http.StatusForbidden, "Only this server's owner can connect an application to it.")
		return
	}
	o.logger.Error().Err(err).Msg("oauth: session lookup failed")
	oauthPage(c, http.StatusInternalServerError, "Internal error.")
}

// authorize shows the consent page to the signed-in owner, or sends the browser through
// GitHub sign-in first and back here.
func (o *oauthServer) authorize(c *gin.Context) {
	r := c.Request
	if origin(o.scheme(r), r.Host) != o.au.origin {
		redirect(c, o.au.origin+r.URL.RequestURI())
		return
	}
	req, code, redirectable := parseAuthz(r.URL.Query())
	if code != "" {
		if !redirectable {
			oauthPage(c, http.StatusBadRequest, "This sign-in request names no client or a redirect off this machine.")
			return
		}
		o.back(c, req, map[string]string{"error": code})
		return
	}
	sess, ok, err := o.owner(r)
	if err != nil {
		o.ownerFailed(c, err)
		return
	}
	if !ok {
		redirect(c, "/auth/github/login?next="+url.QueryEscape(r.URL.RequestURI()))
		return
	}
	u, _ := url.Parse(req.RedirectURI)
	c.Header("Cache-Control", "no-store")
	// Under the server's no-referrer policy a browser sends the form's POST with Origin: null,
	// which hostGuard refuses; same-origin keeps the real Origin here and sends nothing off-site.
	c.Header("Referrer-Policy", "same-origin")
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Status(http.StatusOK)
	_ = consentPage.Execute(c.Writer, consentData{Login: sess.Login, Return: u.Host, Req: req}) // as in oauthPage
}

// decide takes the consent form: it needs this server's Origin (hostGuard checked its value)
// and the owner's session, and answers the client with a code or access_denied.
func (o *oauthServer) decide(c *gin.Context) {
	r := c.Request
	if r.Header.Get("Origin") == "" {
		oauthPage(c, http.StatusForbidden, "A same-origin Origin header is required.")
		return
	}
	r.Body = http.MaxBytesReader(c.Writer, r.Body, oauthFormMax)
	if err := r.ParseForm(); err != nil {
		oauthPage(c, http.StatusBadRequest, "Unreadable form.")
		return
	}
	v := r.PostForm
	v.Set("response_type", "code")
	v.Set("code_challenge_method", "S256")
	req, code, redirectable := parseAuthz(v)
	if code != "" {
		if !redirectable {
			oauthPage(c, http.StatusBadRequest, "This sign-in request names no client or a redirect off this machine.")
			return
		}
		o.back(c, req, map[string]string{"error": code})
		return
	}
	sess, ok, err := o.owner(r)
	if err != nil {
		o.ownerFailed(c, err)
		return
	}
	if !ok {
		oauthPage(c, http.StatusUnauthorized, "Sign in as the owner first.")
		return
	}
	if v.Get("decision") != "approve" {
		o.logger.Info().Str("login", sess.Login).Msg("oauth: access denied by the owner")
		o.back(c, req, map[string]string{"error": "access_denied"})
		return
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	codeValue := base64.RawURLEncoding.EncodeToString(b)
	o.addCode(codeValue, oauthGrant{
		clientID: req.ClientID, redirectURI: req.RedirectURI, challenge: req.Challenge,
		login: sess.Login, ownerEmail: sess.OwnerEmail, user: sess.UserID, at: authNow(),
	})
	o.logger.Info().Str("login", sess.Login).Msg("oauth: access granted")
	o.back(c, req, map[string]string{"code": codeValue})
}

func codeID(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func (o *oauthServer) addCode(code string, g oauthGrant) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var oldest string
	for id, q := range o.codes {
		if g.at.Sub(q.at) >= oauthCodeTTL {
			delete(o.codes, id)
		} else if oldest == "" || q.at.Before(o.codes[oldest].at) {
			oldest = id
		}
	}
	if len(o.codes) >= oauthCodeCap {
		delete(o.codes, oldest)
	}
	o.codes[codeID(code)] = g
}

// takeCode consumes code; ok is false when it is unknown, used or expired.
func (o *oauthServer) takeCode(code string) (oauthGrant, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	id := codeID(code)
	g, ok := o.codes[id]
	delete(o.codes, id)
	return g, ok && authNow().Sub(g.at) < oauthCodeTTL
}

// pkceMatch reports whether verifier hashes (S256) to challenge.
func pkceMatch(verifier, challenge string) bool {
	if !validChallenge(verifier) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

// token trades an authorization code for an access token: a new agent token of the owner.
// Choosing its workspace, repositories and access on the consent page is left to a later change.
func (o *oauthServer) token(c *gin.Context) {
	r := c.Request
	r.Body = http.MaxBytesReader(c.Writer, r.Body, oauthFormMax)
	if err := r.ParseForm(); err != nil {
		oauthError(c, http.StatusBadRequest, "invalid_request", "unreadable form")
		return
	}
	v := r.PostForm
	if v.Get("grant_type") != "authorization_code" {
		oauthError(c, http.StatusBadRequest, "unsupported_grant_type", "only authorization_code is supported")
		return
	}
	g, ok := o.takeCode(v.Get("code"))
	switch {
	case !ok:
		oauthError(c, http.StatusBadRequest, "invalid_grant", "unknown, used or expired code")
		return
	case v.Get("client_id") != g.clientID || v.Get("redirect_uri") != g.redirectURI:
		oauthError(c, http.StatusBadRequest, "invalid_grant", "the code was issued to another client or redirect")
		return
	case !pkceMatch(v.Get("code_verifier"), g.challenge):
		oauthError(c, http.StatusBadRequest, "invalid_grant", "the code verifier does not match")
		return
	case o.au.owner != "" && !strings.EqualFold(g.ownerEmail, o.au.owner):
		oauthError(c, http.StatusBadRequest, "invalid_grant", "the code was not granted by the owner")
		return
	}
	if g.user <= 0 {
		oauthError(c, http.StatusBadRequest, "invalid_grant", "the owner must sign in again")
		return
	}
	// the owner owns the default workspace whatever its member rows say, as on the board
	if err := o.au.st.EnsureOwner(r.Context(), store.DefaultWorkspace, g.user, g.login); err != nil {
		o.logger.Error().Err(err).Msg("oauth: owner not recorded as a member of the default workspace")
		oauthError(c, http.StatusInternalServerError, "server_error", "internal error")
		return
	}
	t, tok, err := o.au.st.CreateAgentToken(r.Context(), store.DefaultWorkspace, store.NewAgentToken{
		UserID: g.user, Name: oauthTokenName(g.clientID), Access: store.AccessWrite, AllRepos: true, TTL: oauthTokenTTL,
	})
	if err != nil {
		if store.CodeOf(err) == store.Quota {
			oauthError(c, http.StatusBadRequest, "invalid_grant", "the owner holds too many agent tokens: revoke one on the board")
			return
		}
		o.logger.Error().Err(err).Msg("oauth: token not stored")
		oauthError(c, http.StatusInternalServerError, "server_error", "internal error")
		return
	}
	o.logger.Info().Str("login", g.login).Int64("token", t.ID).Msg("oauth: access token issued")
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.JSON(http.StatusOK, gin.H{
		"access_token": tok,
		"token_type":   "Bearer",
		"expires_in":   int(oauthTokenTTL / time.Second),
	})
}

// oauthTokenName names the agent token issued to client: by its id when that is short printable ASCII.
func oauthTokenName(client string) string {
	if len(client) > 64 || !printable(client) {
		return "OAuth client"
	}
	return "OAuth " + client
}

type consentData struct {
	Error  string
	Login  string
	Return string
	Req    authzRequest
}

var consentPage = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Authorize · CardOut</title>
<link rel="stylesheet" href="/style.css">
</head>
<body class="oauth-page">
<main class="oauth-card">
<img src="/logo.svg" alt="" width="40" height="40">
{{if .Error}}
<h1>Sign-in stopped</h1>
<p>{{.Error}}</p>
{{else}}
<h1>Allow access to CardOut?</h1>
<p>An application on this computer asks to work on your board as <strong>{{.Login}}</strong>: it reads and changes cards through MCP.</p>
<p class="oauth-note">It returns to <code>{{.Return}}</code>. Allow it only if you just started this sign-in.</p>
<form method="post" action="/oauth/authorize">
<input type="hidden" name="client_id" value="{{.Req.ClientID}}">
<input type="hidden" name="redirect_uri" value="{{.Req.RedirectURI}}">
<input type="hidden" name="code_challenge" value="{{.Req.Challenge}}">
<input type="hidden" name="state" value="{{.Req.State}}">
<input type="hidden" name="resource" value="{{.Req.Resource}}">
<div class="oauth-actions">
<button type="submit" name="decision" value="deny">Deny</button>
<button type="submit" name="decision" value="approve" class="primary">Allow</button>
</div>
</form>
{{end}}
</main>
</body>
</html>
`))
