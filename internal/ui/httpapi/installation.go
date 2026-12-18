// Linking a GitHub App installation to a workspace.

package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// installNow is the clock of pending installs; a pending install lives installTTL, at most
// installCap are kept and at most installsPerUser of one person.
var installNow = time.Now

const (
	installTTL      = 10 * time.Minute
	installCap      = 256
	installsPerUser = 8
)

// appSetupPath is the GitHub App's setup URL: GitHub sends the browser there after an install.
const appSetupPath = "/github/app/setup"

// installer links a GitHub App installation to a workspace. Linking needs the one-time state
// of an install its owner or admin started on the board, in the same session, and the
// installation must be one that person's own GitHub sign-in reaches.
type installer struct {
	*api
	app    repocreds.GitHubApp
	tokens *repocreds.AppTokens
	client *repocreds.ClientCheck // nil unless both the App and GitHub sign-in are on

	mu      sync.Mutex
	pending map[string]pendingInstall // hex SHA-256 of the state -> the install in flight
}

// pendingInstall is an install started on the board, bound to its session and workspace.
type pendingInstall struct {
	state     string
	session   string // hex SHA-256 of the session cookie
	user      int64  // the GitHub user who started it
	workspace int64
	slug      string // the workspace's route slug: "" for the default one
	at        int64  // Unix seconds, from installNow
}

func registerInstallation(r *gin.Engine, a *api, app repocreds.GitHubApp, tokens *repocreds.AppTokens, clientOK bool) {
	in := &installer{api: a, app: app, tokens: tokens, pending: map[string]pendingInstall{}}
	if app != nil && a.au != nil {
		in.client = repocreds.NewClientCheck(app, a.au.ClientID(), clientOK, a.logger, reqctx.Log)
	}
	r.GET(appSetupPath, in.setup)
	v1 := r.Group("/api/v1", a.au.Gate, a.audited)
	for _, g := range []*gin.RouterGroup{v1.Group("", a.inDefault), v1.Group("/w/:slug", a.inWorkspace)} {
		g.GET("/installation", in.status)
		g.POST("/installation/start", in.start)
		g.POST("/installation", in.link)
	}
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// configured answers 404 unless both the GitHub App and GitHub sign-in are on.
func (in *installer) configured(c *gin.Context) bool {
	if in.app == nil || in.au == nil {
		reqctx.ErrorJSON(c, http.StatusNotFound, string(core.NotFound), "the GitHub App is not configured")
		return false
	}
	return true
}

// manager checks the caller is an owner or admin of the route's workspace, on the board in a
// signed-in session, and returns that session and its cookie value.
func (in *installer) manager(c *gin.Context) (sess core.Session, cookie string, ok bool) {
	if !reqctx.BoardSession(c) {
		in.fail(c, &core.Error{Code: core.Forbidden, Message: "only a person on the board can link a GitHub App"})
		return core.Session{}, "", false
	}
	var err error
	if cookie = in.au.SessionValue(c.Request); cookie != "" {
		sess, err = in.au.Lookup(c.Request.Context(), cookie)
	} else {
		err = &core.Error{Code: core.NotFound, Message: "no session"}
	}
	if err != nil {
		in.au.Unauthorized(c, err)
		return core.Session{}, "", false
	}
	if !in.managesApp(c) {
		return core.Session{}, "", false
	}
	return sess, cookie, true
}

// managesApp answers and reports false unless the caller is an owner or admin of the route's
// workspace.
func (in *installer) managesApp(c *gin.Context) bool {
	role, err := in.role(c.Request.Context(), c, routeSlug(c))
	if err == nil && role != core.RoleOwner && role != core.RoleAdmin {
		err = &core.Error{Code: core.Forbidden, Message: "only an owner or admin of this workspace manages its GitHub App"}
	}
	if err != nil {
		in.fail(c, err)
		return false
	}
	return true
}

// status reports whether the App is configured, whether sign-in uses its client ID (clientId:
// match, mismatch or unknown, with both IDs' prefixes on a mismatch) and which installation the
// workspace linked, to its owners and admins; a browser's GET carries no Origin, so no board
// session is needed.
func (in *installer) status(c *gin.Context) {
	if in.app == nil || in.au == nil {
		c.JSON(http.StatusOK, gin.H{"configured": false, "installation": nil})
		return
	}
	if !in.managesApp(c) {
		return
	}
	ws, _ := store.WorkspaceOf(c.Request.Context())
	inst, err := in.st.WorkspaceInstallation(c.Request.Context(), ws)
	if err != nil && core.CodeOf(err) != core.NotFound {
		in.fail(c, err)
		return
	}
	out := gin.H{"configured": true, "installation": nil}
	if err == nil {
		out["installation"] = inst
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), githubTimeout)
	defer cancel()
	state, mm := in.client.Result(ctx)
	out["clientId"] = state
	if mm != nil {
		out["appClientId"], out["signInClientId"] = repocreds.ClientIDPrefixes(mm.App, mm.SignIn)
	}
	c.JSON(http.StatusOK, out)
}

// start begins an install: it returns the App's install page with a new one-time state bound
// to the caller's session and the route's workspace.
func (in *installer) start(c *gin.Context) {
	if !in.configured(c) {
		return
	}
	sess, cookie, ok := in.manager(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), githubTimeout)
	defer cancel()
	slug, err := in.app.Slug(ctx)
	if err != nil {
		reqctx.Log(c.Request.Context(), &in.logger).Warn().Err(err).Msg("github app: slug unreadable")
		in.fail(c, &reqctx.UnavailableError{Msg: "GitHub App: " + githubMessage(ctx, err)})
		return
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	state := hex.EncodeToString(b)
	ws, _ := store.WorkspaceOf(c.Request.Context())
	in.addPending(pendingInstall{state: state, session: digest(cookie), user: sess.UserID, workspace: ws, slug: routeSlug(c), at: installNow().Unix()})
	c.JSON(http.StatusOK, gin.H{"url": "https://github.com/apps/" + url.PathEscape(slug) + "/installations/new?state=" + state})
}

// addPending keeps p, after dropping the expired installs. A person holding installsPerUser
// installs loses their own oldest; past installCap installs the person holding the most loses
// their oldest, so nobody's flood drops the install of a person holding fewer.
func (in *installer) addPending(p pendingInstall) {
	in.mu.Lock()
	defer in.mu.Unlock()
	held := map[int64]int{}
	oldest := map[int64]string{} // user -> the key of their oldest install
	for k, q := range in.pending {
		if p.at-q.at >= int64(installTTL.Seconds()) {
			delete(in.pending, k)
			continue
		}
		held[q.user]++
		if cur, ok := oldest[q.user]; !ok || q.at < in.pending[cur].at {
			oldest[q.user] = k
		}
	}
	switch {
	case held[p.user] >= installsPerUser:
		delete(in.pending, oldest[p.user])
	case len(in.pending) >= installCap:
		var most int64
		found := false
		for u, n := range held {
			if !found || n > held[most] || n == held[most] && in.pending[oldest[u]].at < in.pending[oldest[most]].at {
				most, found = u, true
			}
		}
		delete(in.pending, oldest[most])
	}
	in.pending[digest(p.state)] = p
}

// find returns the live install of state; take also consumes it.
func (in *installer) find(state string, take bool) (pendingInstall, bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	key := digest(state)
	p, ok := in.pending[key]
	if take {
		delete(in.pending, key)
	}
	live := ok && installNow().Unix()-p.at < int64(installTTL.Seconds())
	return p, live && subtle.ConstantTimeCompare([]byte(p.state), []byte(state)) == 1
}

// boardMembers is the board's Members tab of workspace slug ("" = default).
func boardMembers(slug string) string {
	if slug == "" {
		return "/#/repo/settings/members"
	}
	return "/#/w/" + slug + "/repo/settings/members"
}

// setup is where GitHub sends the browser after an install: it hands the installation and
// the state to the board's Members tab, which links them with POST .../installation.
func (in *installer) setup(c *gin.Context) {
	if in.app == nil || in.au == nil {
		reqctx.ErrorJSON(c, http.StatusNotFound, string(core.NotFound), "the GitHub App is not configured")
		return
	}
	q := c.Request.URL.Query()
	state := q.Get("state")
	p, ok := in.find(state, false)
	if !ok {
		reqctx.Redirect(c, boardMembers("")+"?appError=state")
		return
	}
	id, err := strconv.ParseInt(q.Get("installation_id"), 10, 64)
	if err != nil || id <= 0 {
		why := "installation"
		if q.Get("setup_action") == "request" {
			why = "requested" // an organization owner must approve the install first
		}
		reqctx.Redirect(c, boardMembers(p.slug)+"?appError="+why)
		return
	}
	reqctx.Redirect(c, boardMembers(p.slug)+"?"+url.Values{"installation_id": {strconv.FormatInt(id, 10)}, "state": {state}}.Encode())
}

// link links {"installationId", "state"} to the route's workspace once the state is the
// caller's live one for it, their own GitHub sign-in reaches the installation, and they
// administer the account it is on; anything else is forbidden and writes nothing. The state is
// used up either way.
func (in *installer) link(c *gin.Context) {
	if !in.configured(c) {
		return
	}
	var body struct {
		InstallationID int64  `json:"installationId"`
		State          string `json:"state"`
	}
	if err := reqctx.Bind(c, &body); err != nil {
		in.fail(c, err)
		return
	}
	if body.InstallationID <= 0 || body.State == "" {
		in.fail(c, reqctx.Invalid("installationId and state are required"))
		return
	}
	sess, cookie, ok := in.manager(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	ws, _ := store.WorkspaceOf(ctx)
	p, live := in.find(body.State, true)
	if !live || subtle.ConstantTimeCompare([]byte(p.session), []byte(digest(cookie))) != 1 || p.workspace != ws {
		reqctx.Log(c.Request.Context(), &in.logger).Warn().Bool("live", live).Msg("github app link refused: missing, expired, reused or foreign state")
		in.fail(c, &core.Error{Code: core.Forbidden, Message: "this install link expired or belongs to another session or workspace; start again"})
		return
	}
	token, err := in.st.SessionToken(ctx, cookie)
	if err != nil {
		in.au.Unauthorized(c, err)
		return
	}
	gctx, cancel := context.WithTimeout(ctx, githubTimeout)
	defer cancel()
	list, err := in.gh.UserInstallations(gctx, token)
	if err != nil {
		if e, ok := errors.AsType[*gitsrc.ReadError](err); ok && e.Reason == gitsrc.ReasonAuth {
			reqctx.ErrorJSON(c, http.StatusUnauthorized, "unauthorized", "sign in with GitHub")
			return
		}
		reqctx.Log(c.Request.Context(), &in.logger).Warn().Err(err).Msg("github app: user installations unreadable")
		in.fail(c, &reqctx.UnavailableError{Msg: githubMessage(gctx, err)})
		return
	}
	var found *gitsrc.UserInstallation
	for i := range list {
		if list[i].ID == body.InstallationID {
			found = &list[i]
		}
	}
	if found == nil {
		reqctx.Log(c.Request.Context(), &in.logger).Warn().Int64("installation", body.InstallationID).Msg("github app link refused: the caller's sign-in cannot reach the installation")
		in.fail(c, &core.Error{Code: core.Forbidden, Message: "your GitHub account cannot reach installation " + strconv.FormatInt(body.InstallationID, 10)})
		return
	}
	if !in.administers(gctx, c, token, sess.UserID, found) {
		return
	}
	inst, err := in.st.LinkInstallation(ctx, ws, core.Installation{ID: found.ID, Account: found.Account})
	if err != nil {
		in.fail(c, err)
		return
	}
	in.tokens.Forget(inst.ID)
	reqctx.Log(c.Request.Context(), &in.logger).Info().Int64("installation", inst.ID).Str("account", inst.Account).Int64("workspace", ws).Msg("github app installation linked")
	c.JSON(http.StatusOK, inst)
	if repos, err := in.st.ListRepos(ctx); err == nil {
		for _, r := range repos {
			if r.URL != nil {
				in.mc.ReadLater(r.Hash)
			}
		}
	}
}

// administers answers and reports false unless the caller, GitHub user userID signed in with
// token, administers the account inst is on: the user it is installed on, or an active admin of
// its organization. GitHub lists an installation to anyone who reaches one of its repositories,
// and a linked installation reads every repository it covers, so reaching it is not enough.
func (in *installer) administers(ctx context.Context, c *gin.Context, token string, userID int64, inst *gitsrc.UserInstallation) bool {
	var why string
	switch inst.AccountType {
	case "User":
		if inst.AccountID == userID {
			return true
		}
		why = "installation " + strconv.FormatInt(inst.ID, 10) + " is on another GitHub user's account"
	case "Organization":
		admin, err := in.gh.OrgAdmin(ctx, token, inst.Account)
		refused := false
		if e, ok := errors.AsType[*gitsrc.ReadError](err); ok && e.Reason == gitsrc.ReasonAuth {
			refused = true
		}
		if err != nil && !refused {
			reqctx.Log(c.Request.Context(), &in.logger).Warn().Err(err).Msg("github app: organization membership unreadable")
			in.fail(c, &reqctx.UnavailableError{Msg: githubMessage(ctx, err)})
			return false
		}
		if admin {
			return true
		}
		why = "only an admin of the GitHub organization " + inst.Account + " can link its installation"
		if refused {
			why += "; GitHub refused to show your membership, so the App may need the organization Members read permission"
		}
	default:
		why = "only the GitHub user or organization an installation is on can link it"
	}
	reqctx.Log(c.Request.Context(), &in.logger).Warn().Int64("installation", inst.ID).Str("account", inst.Account).Msg("github app link refused: the caller does not administer the installation's account")
	in.fail(c, &core.Error{Code: core.Forbidden, Message: why})
	return false
}
