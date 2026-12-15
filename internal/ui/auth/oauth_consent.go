// The OAuth authorization request and the consent page a member answers it on.

package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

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
// admits only the owner, the CardOut admins and members of a workspace.
func (o *oauthServer) signedIn(r *http.Request) (s core.Session, ok bool, err error) {
	s, err = o.au.Current(r)
	if core.CodeOf(err) == core.NotFound {
		return core.Session{}, false, nil
	}
	return s, err == nil, err
}

// sessionFailed answers a failed session or workspace lookup.
func (o *oauthServer) sessionFailed(c *gin.Context, err error) {
	reqctx.Log(c.Request.Context(), &o.logger).Error().Err(err).Msg("oauth: session lookup failed")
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
		id, err := o.au.st.WorkspaceID(ctx, WorkspaceSlug(w.Slug))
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
	if NeedsGrant(w.Role) {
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
		reqctx.Redirect(c, o.au.origin+r.URL.RequestURI())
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
		reqctx.Redirect(c, "/auth/github/login?next="+url.QueryEscape(r.URL.RequestURI()))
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
	o.consentFormAction(c, u)
	// Under the server's no-referrer policy a browser sends the form's POST with Origin: null,
	// which the host guard refuses; same-origin keeps the real Origin here and sends nothing off-site.
	c.Header("Referrer-Policy", "same-origin")
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Status(http.StatusOK)
	_ = consentPage.Execute(c.Writer, consentData{ // as in oauthPage
		Login: sess.Login, Return: u.Host, Req: req,
		Workspaces: list, Workspace: w, Repos: repos, CanWrite: w.Role != core.RoleViewer,
	})
}

// consentFormAction widens the listener's form-action 'self' on the consent page: its forms are
// answered with a redirect, which form-action checks too, to the client's loopback callback
// (redirect, which loopbackRedirect checked: a loopback host and a numeric port) or, signed out
// meanwhile, to GitHub's sign-in. Without the listener's policy it sets none.
func (o *oauthServer) consentFormAction(c *gin.Context, redirect *url.URL) {
	const self = "form-action 'self'"
	csp := c.Writer.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, self) {
		return
	}
	sources := self + " " + redirect.Scheme + "://" + redirect.Host
	if gh, err := url.Parse(o.au.cfg.Endpoint.AuthURL); err == nil && gh.Scheme == "https" && gh.Host != "" && !strings.ContainsAny(gh.Host, " ;,'") {
		sources += " https://" + gh.Host
	}
	c.Header("Content-Security-Policy", strings.Replace(csp, self, sources, 1))
}

// decide takes the consent form: it needs this server's Origin (the host guard checked its value)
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
		reqctx.Log(c.Request.Context(), &o.logger).Info().Str("login", sess.Login).Msg("oauth: access denied by the member")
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
	reqctx.Log(c.Request.Context(), &o.logger).Info().Str("login", sess.Login).Str("workspace", w.Slug).Str("access", sc.access).
		Bool("all_repos", sc.allRepos).Int("repos", len(sc.repos)).Msg("oauth: access granted")
	o.back(c, req, map[string]string{"code": codeValue})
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
