package server

// OAuth sign-in for MCP clients in service mode, after the MCP authorization spec: CardOut is
// both the protected resource (/mcp) and its authorization server. A client finds the server
// from the 401's resource_metadata (RFC 9728) and its metadata (RFC 8414), registers a loopback
// redirect (RFC 7591), sends a member through /oauth/authorize (GitHub sign-in when there is no
// session, then a consent page) with PKCE S256, and trades the code at /oauth/token for an
// access token. On the consent page the member chooses one of their workspaces, every repository
// they reach there or some of them, and read or write access; the token is an agent token of
// theirs with that scope, never a session, so the database keeps only its hash.
//
// Registration is stateless: every client is public and may only redirect to loopback, so the
// code can reach only a program on the member's own machine, and PKCE binds it to the client that
// asked. Codes live in memory for oauthCodeTTL and are used once.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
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

// oauthGrant is what an authorization code stands for until it is traded: the client, the member
// who consented and the scope they chose.
type oauthGrant struct {
	clientID, redirectURI, challenge string
	login                            string
	user                             int64
	owner                            bool // the server's owner, who owns the default workspace
	workspace                        int64
	access                           string
	allRepos                         bool
	repos                            []string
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
	reqLog(c.Request.Context(), &o.logger).Info().Str("client_name", name).Msg("oauth client registered")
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

// signedIn is the session r carries; ok is false without one. err is a store failure. The gate
// admits only the owner and members of a workspace.
func (o *oauthServer) signedIn(r *http.Request) (s core.Session, ok bool, err error) {
	s, err = o.au.current(r)
	if core.CodeOf(err) == core.NotFound {
		return core.Session{}, false, nil
	}
	return s, err == nil, err
}

// sessionFailed answers a failed session or workspace lookup.
func (o *oauthServer) sessionFailed(c *gin.Context, err error) {
	reqLog(c.Request.Context(), &o.logger).Error().Err(err).Msg("oauth: session lookup failed")
	oauthPage(c, http.StatusInternalServerError, "Internal error.")
}

// consentWorkspace is a workspace the signed-in member may give an application access to.
type consentWorkspace struct {
	core.Workspace
	ID int64
}

// workspaces lists the workspaces s's member belongs to, with their role in each; the owner
// always owns the default one, as on the board.
func (o *oauthServer) workspaces(ctx context.Context, s core.Session) ([]consentWorkspace, error) {
	list, err := o.au.st.ListWorkspaces(ctx, s.UserID)
	if err != nil {
		return nil, err
	}
	var out []consentWorkspace
	for _, w := range list {
		if w.Slug == "default" && o.au.isOwner(s) {
			w.Role = core.RoleOwner
		}
		if w.Role == "" {
			continue
		}
		id, err := o.au.st.WorkspaceID(ctx, workspaceSlug(w.Slug))
		if err != nil {
			return nil, err
		}
		out = append(out, consentWorkspace{Workspace: w, ID: id})
	}
	return out, nil
}

// pickWorkspace is the workspace of list named slug ("default" for the default one); with slug
// empty, the default one, else the first. ok is false when the member is in none, or not in the
// one named.
func pickWorkspace(list []consentWorkspace, slug string) (consentWorkspace, bool) {
	for _, w := range list {
		if w.Slug == slug || slug == "" && w.Slug == "default" {
			return w, true
		}
	}
	if slug == "" && len(list) > 0 {
		return list[0], true
	}
	return consentWorkspace{}, false
}

// reposOf lists the repositories of w that its member reaches: every one for an owner or admin,
// the ones granted to them for anyone else.
func (o *oauthServer) reposOf(ctx context.Context, s core.Session, w consentWorkspace) ([]core.Repo, error) {
	ctx = store.InWorkspace(ctx, w.ID)
	if needsGrant(w.Role) {
		ctx = store.AsGrantee(ctx, core.GrantMember, strconv.FormatInt(s.UserID, 10))
	}
	return o.au.st.ListRepos(ctx)
}

// consentScope is the scope a consent form chose: access, and every repository or the ones named.
type consentScope struct {
	access   string
	allRepos bool
	repos    []string
}

// readScope reads the scope v chose in w, whose repositories are repos; msg says why it is refused.
// A form without the fields (an older page) chooses write access to every repository, or read
// for a viewer.
func readScope(v url.Values, w consentWorkspace, repos []core.Repo) (consentScope, string) {
	sc := consentScope{access: v.Get("access"), allRepos: v.Get("repos") != "some"}
	viewer := w.Role == core.RoleViewer
	switch {
	case sc.access == "" && viewer:
		sc.access = core.AccessRead
	case sc.access == "":
		sc.access = core.AccessWrite
	case sc.access != core.AccessRead && sc.access != core.AccessWrite:
		return sc, "Choose read or write access."
	}
	if viewer && sc.access == core.AccessWrite {
		return sc, "A viewer can give read access only."
	}
	if sc.allRepos {
		return sc, ""
	}
	for _, h := range v["repo"] {
		if !slices.ContainsFunc(repos, func(r core.Repo) bool { return r.Hash == h }) {
			return sc, "Choose repositories of this workspace that you can reach."
		}
		if !slices.Contains(sc.repos, h) {
			sc.repos = append(sc.repos, h)
		}
	}
	switch {
	case len(sc.repos) == 0:
		return sc, "Choose at least one repository, or every repository."
	case len(sc.repos) > core.MaxTokenRepos:
		return sc, "Choose at most " + strconv.Itoa(core.MaxTokenRepos) + " repositories, or every repository."
	}
	return sc, ""
}

// authorize shows the consent page for workspace ?workspace= (see pickWorkspace) to a signed-in
// member, or sends the browser through GitHub sign-in first and back here.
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
	sess, ok, err := o.signedIn(r)
	if err != nil {
		o.sessionFailed(c, err)
		return
	}
	if !ok {
		redirect(c, "/auth/github/login?next="+url.QueryEscape(r.URL.RequestURI()))
		return
	}
	list, err := o.workspaces(r.Context(), sess)
	if err != nil {
		o.sessionFailed(c, err)
		return
	}
	w, ok := pickWorkspace(list, r.URL.Query().Get("workspace"))
	if !ok {
		oauthPage(c, http.StatusForbidden, "You are not a member of that workspace.")
		return
	}
	repos, err := o.reposOf(r.Context(), sess, w)
	if err != nil {
		o.sessionFailed(c, err)
		return
	}
	u, _ := url.Parse(req.RedirectURI)
	c.Header("Cache-Control", "no-store")
	// Under the server's no-referrer policy a browser sends the form's POST with Origin: null,
	// which hostGuard refuses; same-origin keeps the real Origin here and sends nothing off-site.
	c.Header("Referrer-Policy", "same-origin")
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Status(http.StatusOK)
	_ = consentPage.Execute(c.Writer, consentData{ // as in oauthPage
		Login: sess.Login, Return: u.Host, Req: req,
		Workspaces: list, Workspace: w, Repos: repos, CanWrite: w.Role != core.RoleViewer,
	})
}

// decide takes the consent form: it needs this server's Origin (hostGuard checked its value)
// and the session of a member of the workspace it names, and answers the client with a code for
// the scope chosen, or access_denied.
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
	sess, ok, err := o.signedIn(r)
	if err != nil {
		o.sessionFailed(c, err)
		return
	}
	if !ok {
		oauthPage(c, http.StatusUnauthorized, "Sign in first.")
		return
	}
	if v.Get("decision") != "approve" {
		reqLog(c.Request.Context(), &o.logger).Info().Str("login", sess.Login).Msg("oauth: access denied by the member")
		o.back(c, req, map[string]string{"error": "access_denied"})
		return
	}
	list, err := o.workspaces(r.Context(), sess)
	if err != nil {
		o.sessionFailed(c, err)
		return
	}
	w, ok := pickWorkspace(list, v.Get("workspace"))
	if !ok {
		oauthPage(c, http.StatusForbidden, "You are not a member of that workspace.")
		return
	}
	repos, err := o.reposOf(r.Context(), sess, w)
	if err != nil {
		o.sessionFailed(c, err)
		return
	}
	sc, msg := readScope(v, w, repos)
	if msg != "" {
		oauthPage(c, http.StatusBadRequest, msg)
		return
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	codeValue := base64.RawURLEncoding.EncodeToString(b)
	o.addCode(codeValue, oauthGrant{
		clientID: req.ClientID, redirectURI: req.RedirectURI, challenge: req.Challenge,
		login: sess.Login, user: sess.UserID, owner: o.au.isOwner(sess),
		workspace: w.ID, access: sc.access, allRepos: sc.allRepos, repos: sc.repos, at: authNow(),
	})
	reqLog(c.Request.Context(), &o.logger).Info().Str("login", sess.Login).Str("workspace", w.Slug).Str("access", sc.access).
		Bool("all_repos", sc.allRepos).Int("repos", len(sc.repos)).Msg("oauth: access granted")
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

// token trades an authorization code for an access token: a new agent token of the member who
// consented, for the workspace, repositories and access they chose. CreateAgentToken checks again
// that they are a member of it and reach those repositories.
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
	}
	if g.user <= 0 {
		oauthError(c, http.StatusBadRequest, "invalid_grant", "sign in again")
		return
	}
	ctx := store.AuditAs(r.Context(), core.Actor{Kind: "human", Name: g.login})
	// the owner owns the default workspace whatever its member rows say, as on the board
	if g.owner && g.workspace == core.DefaultWorkspace {
		if err := o.au.st.EnsureOwner(ctx, core.DefaultWorkspace, g.user, g.login); err != nil {
			reqLog(c.Request.Context(), &o.logger).Error().Err(err).Msg("oauth: owner not recorded as a member of the default workspace")
			oauthError(c, http.StatusInternalServerError, "server_error", "internal error")
			return
		}
	}
	t, tok, err := o.au.st.CreateAgentToken(ctx, g.workspace, core.NewAgentToken{
		UserID: g.user, Name: oauthTokenName(g.clientID), Access: g.access, AllRepos: g.allRepos, Repos: g.repos, TTL: oauthTokenTTL,
		Via: "oauth",
	})
	if err != nil {
		switch core.CodeOf(err) {
		case core.Quota:
			oauthError(c, http.StatusBadRequest, "invalid_grant", "you hold too many agent tokens: revoke one on the board")
			return
		case core.ReadOnly:
			oauthError(c, http.StatusBadRequest, "invalid_grant", "the workspace is read only: it is over its plan")
			return
		case core.NotFound, core.Invalid:
			oauthError(c, http.StatusBadRequest, "invalid_grant", "you no longer reach the workspace or repositories chosen")
			return
		}
		reqLog(c.Request.Context(), &o.logger).Error().Err(err).Msg("oauth: token not stored")
		oauthError(c, http.StatusInternalServerError, "server_error", "internal error")
		return
	}
	reqLog(c.Request.Context(), &o.logger).Info().Str("login", g.login).Int64("token", t.ID).Msg("oauth: access token issued")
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
	Error      string
	Login      string
	Return     string
	Req        authzRequest
	Workspaces []consentWorkspace // the member's, to choose from
	Workspace  consentWorkspace   // the one the form gives access to
	Repos      []core.Repo        // the repositories of Workspace the member reaches
	CanWrite   bool               // the member may give write access there
}

var consentPage = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Authorize · CardOut</title>
<link rel="stylesheet" href="/css/tokens.css">
<link rel="stylesheet" href="/css/base.css">
<link rel="stylesheet" href="/css/oauth.css">
<link rel="stylesheet" href="/css/motion.css">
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
{{if gt (len .Workspaces) 1}}
<form method="get" action="/oauth/authorize" class="oauth-switch">
<input type="hidden" name="response_type" value="code">
<input type="hidden" name="code_challenge_method" value="S256">
<input type="hidden" name="client_id" value="{{.Req.ClientID}}">
<input type="hidden" name="redirect_uri" value="{{.Req.RedirectURI}}">
<input type="hidden" name="code_challenge" value="{{.Req.Challenge}}">
<input type="hidden" name="state" value="{{.Req.State}}">
<input type="hidden" name="resource" value="{{.Req.Resource}}">
<label>Workspace <select name="workspace">{{range .Workspaces}}<option value="{{.Slug}}"{{if eq .Slug $.Workspace.Slug}} selected{{end}}>{{.Name}}</option>{{end}}</select></label>
<button type="submit">Switch</button>
</form>
{{end}}
<form method="post" action="/oauth/authorize">
<input type="hidden" name="client_id" value="{{.Req.ClientID}}">
<input type="hidden" name="redirect_uri" value="{{.Req.RedirectURI}}">
<input type="hidden" name="code_challenge" value="{{.Req.Challenge}}">
<input type="hidden" name="state" value="{{.Req.State}}">
<input type="hidden" name="resource" value="{{.Req.Resource}}">
<input type="hidden" name="workspace" value="{{.Workspace.Slug}}">
<fieldset>
<legend>Repositories in <strong>{{.Workspace.Name}}</strong></legend>
<label><input type="radio" name="repos" value="all" checked> Every repository you reach there, including ones added later</label>
{{if .Repos}}<label><input type="radio" name="repos" value="some"> Only these:</label>
<ul class="oauth-repos">{{range .Repos}}
<li><label><input type="checkbox" name="repo" value="{{.Hash}}"> {{.Name}} <code>{{.Hash}}</code></label></li>{{end}}
</ul>{{end}}
</fieldset>
<fieldset>
<legend>Access</legend>
{{if .CanWrite}}<label><input type="radio" name="access" value="write" checked> Read and change cards</label>
{{end}}<label><input type="radio" name="access" value="read"{{if not .CanWrite}} checked{{end}}> Read only</label>
</fieldset>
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
