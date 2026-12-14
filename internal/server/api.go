package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

const maxBody = 1 << 20

type api struct {
	st      store.Store
	broker  *notify.Broker
	mc      *mergecheck.Checker
	rd      gitsrc.Reader     // probes a repository before it is stored
	creds   *repocreds.Picker // picks the token a repository's issues are read with
	logger  zerolog.Logger
	drain   *Drain
	perUser int   // how many workspaces one login may own; 0 turns creating them off
	au      *auth // nil while GitHub sign-in is off
	gh      gitsrc.GitHubAPI
	service bool     // service mode: the default workspace has members of its own
	admins  []string // the CardOut admins' GitHub logins; none = the server's owner
	limits  *limiter
}

func registerAPI(r *gin.Engine, logger zerolog.Logger, st store.Store, b *notify.Broker, mc *mergecheck.Checker, rd gitsrc.Reader,
	creds *repocreds.Picker, au *auth, gh gitsrc.GitHubAPI, d *Drain, perUser int, service bool, admins []string, lim *limiter) *api {
	a := &api{st: st, broker: b, mc: mc, rd: rd, creds: creds, logger: logger, drain: d, perUser: perUser, au: au, gh: gh, service: service, admins: admins, limits: lim}
	p := &picker{au: au, gh: gh, st: st, mc: mc, logger: logger, api: a}
	ii := &issueImporter{api: a, au: au, gh: gh}
	v1 := r.Group("/api/v1", au.gate, a.audited)
	v1.GET("/workspaces", a.listWorkspaces)
	v1.POST("/workspaces", a.createWorkspace)
	v1.DELETE("/w/:slug", a.deleteWorkspace)
	v1.PUT("/admin/plans/:name", a.admin, a.setPlan)
	v1.PUT("/admin/w/:slug/plan", a.admin, a.assignPlan)
	v1.GET("/admin/audit", a.admin, a.serverAudit)
	// /api/v1/... is the default workspace; /api/v1/w/:slug/... the workspace :slug
	scoped := []*gin.RouterGroup{v1.Group("", a.inDefault), v1.Group("/w/:slug", a.inWorkspace)}
	for _, g := range scoped {
		g.GET("/github/repos", p.list)
		g.POST("/github/import", p.importRepos)
		g.GET("/overview", a.overview)
		g.GET("/plan", a.workspacePlan)
		g.GET("/events", a.allEvents)
		g.GET("/repos", a.listRepos)
		g.POST("/repos", a.createRepo)
		// a member or viewer reaches a repository, and its cards, only through a grant
		read, write, manage := a.repoAccess(needRead), a.repoAccess(needWrite), a.repoAccess(needManage)
		g.PATCH("/repos/:hash", manage, a.updateRepo)
		g.DELETE("/repos/:hash", manage, a.deleteRepo)
		g.POST("/repos/:hash/refresh", write, a.refreshRepo)
		g.POST("/repos/:hash/link-login", manage, p.linkLogin)
		g.GET("/repos/:hash/cards", read, a.listCards)
		g.GET("/repos/:hash/counts", read, a.counts)
		g.GET("/repos/:hash/rules", read, a.rules)
		g.GET("/repos/:hash/runs", read, a.runs)
		g.GET("/repos/:hash/events", read, a.events)
		g.POST("/repos/:hash/cards", write, a.createCard)
		g.POST("/repos/:hash/merged/close", write, a.closeMerged)
		g.POST("/repos/:hash/issues/import", write, ii.importIssues)
		g.GET("/cards/:key", a.resolveKey, read, a.getCard)
		g.PATCH("/cards/:key", a.resolveKey, write, a.updateCard)
		g.GET("/cards/:key/ancestors", a.resolveKey, read, a.ancestors)
		g.GET("/cards/:key/tree", a.resolveKey, read, a.tree)
		g.POST("/cards/:key/tree", a.resolveKey, write, a.fileTrees)
		g.POST("/cards/:key/move", a.resolveKey, write, a.move)
		g.POST("/cards/:key/convert", a.resolveKey, write, a.convert)
		g.POST("/cards/:key/comments", a.resolveKey, write, a.comment)
		g.POST("/cards/:key/close", a.resolveKey, write, a.closeCard)
		g.POST("/cards/:key/unblock", a.resolveKey, write, a.unblock)
		g.POST("/cards/:key/queue", a.resolveKey, write, a.queue)
		g.POST("/cards/:key/unqueue", a.resolveKey, write, a.unqueue)
		g.GET("/members", a.listMembers)
		g.POST("/members", a.addMember)
		g.PATCH("/members/:id", a.setMemberRole)
		g.GET("/grants", a.listGrants)
		g.PUT("/grants", a.setGrant)
		g.DELETE("/grants", a.removeGrant)
		g.DELETE("/members/:id", a.removeMember)
		g.GET("/tokens", a.listTokens)
		g.POST("/tokens", a.createToken)
		g.DELETE("/tokens/:id", a.revokeToken)
		g.GET("/audit", a.workspaceAudit)
		g.GET("/export", a.exportWorkspace)
		g.POST("/import", a.importWorkspace)
	}
	return a
}

func errorJSON(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": message}})
}

var codeStatus = map[core.Code]int{
	core.Invalid:   http.StatusBadRequest,
	core.CrossRepo: http.StatusBadRequest,
	core.NotFound:  http.StatusNotFound,
	core.Forbidden: http.StatusConflict,
	core.Conflict:  http.StatusConflict,
	core.Busy:      http.StatusServiceUnavailable,
	core.Quota:     http.StatusConflict,
	core.ReadOnly:  http.StatusLocked,
}

func (a *api) fail(c *gin.Context, err error) {
	if e, ok := errors.AsType[*unavailableError](err); ok {
		errorJSON(c, http.StatusBadGateway, "unavailable", e.msg)
		return
	}
	if e, ok := errors.AsType[*core.Error](err); ok {
		if status, known := codeStatus[e.Code]; known {
			errorJSON(c, status, string(e.Code), e.Message)
			return
		}
	}
	reqLog(c.Request.Context(), &a.logger).Error().Err(err).
		Str("method", c.Request.Method).
		Str("path", c.Request.URL.Path).
		Msg("request failed")
	errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
}

func invalid(message string) error {
	return &core.Error{Code: core.Invalid, Message: message}
}

// readBody returns the request body, limited to maxBody bytes.
func readBody(c *gin.Context) ([]byte, error) {
	b, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxBody))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, invalid("request body too large")
		}
		return nil, err
	}
	return b, nil
}

// decodeObject reads the body as one JSON object, rejecting trailing data.
func decodeObject(c *gin.Context) (map[string]json.RawMessage, error) {
	b, err := readBody(c)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&fields); err != nil || fields == nil {
		return nil, invalid("invalid request body: expected a JSON object")
	}
	if dec.More() {
		return nil, invalid("invalid request body: trailing data")
	}
	return fields, nil
}

// bind decodes the body into the struct pointed to by v; every key must
// exactly match one of its json tags.
func bind(c *gin.Context, v any) error {
	fields, err := decodeObject(c)
	if err != nil {
		return err
	}
	allowed := map[string]reflect.StructField{}
	t := reflect.TypeOf(v).Elem()
	for i := range t.NumField() {
		f := t.Field(i)
		allowed[f.Tag.Get("json")] = f
	}
	rv := reflect.ValueOf(v).Elem()
	for name, raw := range fields {
		f, ok := allowed[name]
		if !ok {
			return invalid("unknown field " + name)
		}
		if err := json.Unmarshal(raw, rv.FieldByIndex(f.Index).Addr().Interface()); err != nil {
			return invalid("invalid " + name + ": " + err.Error())
		}
	}
	return nil
}

func respond[T any](a *api, c *gin.Context, status int, v T, err error) {
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(status, v)
}

func (a *api) listRepos(c *gin.Context) {
	repos, err := a.st.ListRepos(c.Request.Context())
	respond(a, c, http.StatusOK, repos, err)
}

func (a *api) overview(c *gin.Context) {
	repos, err := a.st.Overview(c.Request.Context())
	respond(a, c, http.StatusOK, gin.H{"repos": repos}, err)
}

func (a *api) createRepo(c *gin.Context) {
	var in struct {
		Hash      *string `json:"hash"`
		URL       string  `json:"url"`
		Name      string  `json:"name"`
		Token     *string `json:"token"`
		Workspace string  `json:"workspace"` // a slug; "" or "default" = the default workspace
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	if in.Hash != nil {
		a.fail(c, invalid("hash is generated by the server"))
		return
	}
	u, err := core.ParseRepoURL(in.URL)
	if err != nil {
		a.fail(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), mergecheck.Timeout)
	defer cancel()
	// the route names the workspace; "workspace" in the body, kept from before /api/v1/w/:slug,
	// may name it on /api/v1/repos only
	slug := routeSlug(c)
	if in.Workspace != "" {
		if c.Param("slug") != "" && workspaceSlug(in.Workspace) != slug {
			a.fail(c, invalid("workspace "+in.Workspace+" is not the one the URL names"))
			return
		}
		slug = workspaceSlug(in.Workspace)
	}
	if err := a.manages(ctx, c, slug); err != nil {
		a.fail(c, err)
		return
	}
	workspace, err := a.st.WorkspaceID(ctx, slug)
	if err != nil {
		a.fail(c, err)
		return
	}
	ctx = store.InWorkspace(ctx, workspace)
	// the host is checked before the probe reaches it
	if err := a.st.CheckGitHost(ctx, slug, u.Host); err != nil {
		a.fail(c, err)
		return
	}
	if err := claimed(ctx, a.st, slug, u.Canonical); err != nil {
		a.fail(c, err)
		return
	}
	if err := a.probe(ctx, u, in.Token); err != nil {
		a.fail(c, err)
		return
	}
	repo, err := a.st.CreateRepo(ctx, core.NewRepo{URL: in.URL, Name: in.Name, Token: in.Token, Workspace: workspace})
	if err == nil {
		repo, _, err = a.mc.Refresh(ctx, repo.Hash)
	}
	respond(a, c, http.StatusCreated, repo, err)
}

// claimed returns the store's Conflict when a repository of workspace slug ("" = default)
// already has the canonical URL; ctx is scoped to that workspace, so only its repos are read.
func claimed(ctx context.Context, st store.RepoLister, slug, canonical string) error {
	repos, err := st.ListRepos(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(repos, func(r core.Repo) bool {
		return r.Workspace == slug && r.URL != nil && *r.URL == canonical
	})
	if i < 0 {
		return nil
	}
	r := repos[i]
	return &core.Error{Code: core.Conflict, Message: "repository " + canonical + " already exists as " + r.Hash}
}

// repoByURL returns the repository of ctx's workspace whose URL is canonical; found is false
// when there is none.
func repoByURL(ctx context.Context, st store.RepoLister, canonical string) (core.Repo, bool, error) {
	repos, err := st.ListRepos(ctx)
	if err != nil {
		return core.Repo{}, false, err
	}
	for _, r := range repos {
		if r.URL != nil && *r.URL == canonical {
			return r, true, nil
		}
	}
	return core.Repo{}, false, nil
}

// probe rejects a token for a non-GitHub host, then checks the repository is readable.
func (a *api) probe(ctx context.Context, u core.RepoURL, token *string) error {
	var tok string
	if token != nil {
		if !u.GitHub {
			return invalid("a token is only accepted for github.com repositories")
		}
		tok = strings.TrimSpace(*token)
	}
	return probeRepo(ctx, a.rd, u, tok)
}

// updateRepo applies {"url"?, "name"?, "token"?: string|null}; a new URL or token is probed first.
// Only a person on the board may rename; a blank name goes back to owner/repo.
func (a *api) updateRepo(c *gin.Context) {
	fields, err := decodeObject(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	var p core.RepoPatch
	for name, raw := range fields {
		null := string(bytes.TrimSpace(raw)) == "null"
		var dst any
		switch name {
		case "url":
			p.SetURL, dst = true, &p.URL
		case "name":
			p.SetName, dst = true, &p.Name
		case "token":
			p.SetToken, dst = true, &p.Token
		default:
			a.fail(c, invalid("unknown field "+name))
			return
		}
		if null && name != "token" {
			a.fail(c, invalid(name+" cannot be null"))
			return
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			a.fail(c, invalid("invalid "+name+": "+err.Error()))
			return
		}
	}
	if p.SetName && !boardSession(c) {
		a.fail(c, &core.Error{Code: core.Forbidden, Message: "only a person on the board can rename a repository"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), mergecheck.Timeout)
	defer cancel()
	hash := c.Param("hash")
	cur, err := store.FindRepo(ctx, a.st, hash)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.probePatch(ctx, hash, cur, p); err != nil {
		a.fail(c, err)
		return
	}
	repo, err := a.st.UpdateRepo(ctx, hash, p)
	if err == nil && (p.SetURL || p.SetToken) {
		repo, _, err = a.mc.Refresh(ctx, hash)
	}
	respond(a, c, http.StatusOK, repo, err)
}

// probePatch probes the repository when a patch adds a URL to a legacy repo or sets a token;
// the store validates the rest.
func (a *api) probePatch(ctx context.Context, hash string, cur core.Repo, p core.RepoPatch) error {
	raw := ""
	switch {
	case p.SetURL && cur.URL == nil:
		raw = p.URL
	case p.SetURL:
		u, err := core.ParseRepoURL(p.URL)
		if err != nil {
			return err
		}
		if u.Canonical != *cur.URL {
			return invalid("repository " + hash + " already has a URL; it cannot be changed")
		}
		fallthrough
	case cur.URL != nil:
		if !p.SetToken || p.Token == nil {
			return nil
		}
		raw = *cur.URL
	default:
		return nil
	}
	u, err := core.ParseRepoURL(raw)
	if err != nil {
		return err
	}
	if cur.URL == nil {
		if err := a.st.CheckGitHost(ctx, cur.Workspace, u.Host); err != nil {
			return err
		}
		if err := claimed(ctx, a.st, cur.Workspace, u.Canonical); err != nil {
			return err
		}
	}
	var token *string
	if p.SetToken {
		token = p.Token
	}
	return a.probe(ctx, u, token)
}

// deleteRepo removes the repository and all its cards for good; only a person on the board may.
func (a *api) deleteRepo(c *gin.Context) {
	if !boardSession(c) {
		a.fail(c, &core.Error{Code: core.Forbidden, Message: "only a person on the board can delete a repository"})
		return
	}
	if err := a.st.DeleteRepo(c.Request.Context(), c.Param("hash"), actor(c)); err != nil {
		a.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (a *api) refreshRepo(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), mergecheck.Timeout)
	defer cancel()
	repo, _, err := a.mc.Refresh(ctx, c.Param("hash"))
	respond(a, c, http.StatusOK, repo, err)
}

func (a *api) listCards(c *gin.Context) {
	cards, err := a.st.ListCards(c.Request.Context(), core.CardFilter{
		Repo:   c.Param("hash"),
		Status: c.QueryArray("status"),
		Type:   c.QueryArray("type"),
		Query:  c.Query("q"),
	})
	respond(a, c, http.StatusOK, cards, err)
}

func (a *api) counts(c *gin.Context) {
	n, err := a.st.Counts(c.Request.Context(), c.Param("hash"))
	respond(a, c, http.StatusOK, n, err)
}

func (a *api) rules(c *gin.Context) {
	ctx := c.Request.Context()
	if _, err := store.FindRepo(ctx, a.st, c.Param("hash")); err != nil {
		a.fail(c, err)
		return
	}
	r, err := a.st.GetRules(ctx, c.Param("hash"))
	if err != nil {
		a.fail(c, err)
		return
	}
	sources, by, err := a.st.RulesSources(ctx, c.Param("hash"))
	respond(a, c, http.StatusOK, rulesOut{Rules: r, Sources: sources, DefaultsBy: by}, err)
}

// rulesOut is GET /repos/:hash/rules: the rules in force, where each key comes from (built-in,
// home or repo; absent for rules synced before sources were kept) and, while a key comes from the
// home defaults, the agent that sent them.
type rulesOut struct {
	core.Rules
	Sources    map[string]string `json:"sources,omitempty"`
	DefaultsBy string            `json:"defaultsBy,omitempty"`
}

// runsLimit is how many run reports GET /repos/:hash/runs returns without ?limit.
const runsLimit = 10

func (a *api) runs(c *gin.Context) {
	limit := runsLimit
	if v := c.Query("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			a.fail(c, invalid(fmt.Sprintf("limit must be 1..%d", core.MaxRunReports)))
			return
		}
		limit = n
	}
	r, err := a.st.ListRunReports(c.Request.Context(), c.Param("hash"), limit)
	respond(a, c, http.StatusOK, gin.H{"runs": r}, err)
}

func (a *api) createCard(c *gin.Context) {
	var in struct {
		Type      string   `json:"type"`
		Subject   string   `json:"subject"`
		Summary   string   `json:"summary"`
		AC        []string `json:"ac"`
		Parent    *string  `json:"parent"`
		Agent     *string  `json:"agent"`
		Model     *string  `json:"model"`
		DependsOn []string `json:"dependsOn"`
		Routine   bool     `json:"routine"`
		Place     string   `json:"place"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.st.CreateCard(c.Request.Context(), core.NewCard{
		Repo:      c.Param("hash"),
		Type:      in.Type,
		Subject:   in.Subject,
		Summary:   in.Summary,
		AC:        in.AC,
		Parent:    in.Parent,
		Agent:     in.Agent,
		Model:     in.Model,
		DependsOn: in.DependsOn,
		Routine:   in.Routine,
		Place:     in.Place,
	}, actor(c))
	respond(a, c, http.StatusCreated, card, err)
}

// resolveKey turns a short :key CO-<ID> into its full key, in the ?repo= repository when given.
func (a *api) resolveKey(c *gin.Context) {
	key, err := a.st.ResolveKey(c.Request.Context(), c.Param("key"), c.Query("repo"))
	if err != nil {
		a.fail(c, err)
		return
	}
	for i := range c.Params {
		if c.Params[i].Key == "key" {
			c.Params[i].Value = key
		}
	}
}

func (a *api) getCard(c *gin.Context) {
	card, err := a.st.GetCard(c.Request.Context(), c.Param("key"))
	respond(a, c, http.StatusOK, card, err)
}

func (a *api) updateCard(c *gin.Context) {
	p, err := bindPatch(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.st.UpdateCard(c.Request.Context(), c.Param("key"), p, actor(c))
	respond(a, c, http.StatusOK, card, err)
}

// clearable returns the value and Set flag of a patch field that null clears, or nils.
func clearable(p *core.CardPatch, name string) (**string, *bool) {
	switch name {
	case "parent":
		return &p.Parent, &p.SetParent
	case "branch":
		return &p.Branch, &p.SetBranch
	case "pr":
		return &p.PR, &p.SetPR
	case "agent":
		return &p.Agent, &p.SetAgent
	case "model":
		return &p.Model, &p.SetModel
	case "stackedOn":
		return &p.StackedOn, &p.SetStackedOn
	}
	return nil, nil
}

// bindPatch decodes a PATCH body; only "parent", "branch", "pr", "agent", "model" and "stackedOn" may be null
// (null clears them).
func bindPatch(c *gin.Context) (core.CardPatch, error) {
	var p core.CardPatch
	fields, err := decodeObject(c)
	if err != nil {
		return p, err
	}
	for name, raw := range fields {
		if nullable, set := clearable(&p, name); set != nil {
			*set = true
			if err := json.Unmarshal(raw, nullable); err != nil {
				return p, invalid("invalid " + name + ": " + err.Error())
			}
			continue
		}
		if string(bytes.TrimSpace(raw)) == "null" {
			return p, invalid(name + " cannot be null")
		}
		var dst any
		switch name {
		case "subject":
			p.Subject = new(string)
			dst = p.Subject
		case "summary":
			p.Summary = new(string)
			dst = p.Summary
		case "type":
			p.Type = new(string)
			dst = p.Type
		case "ac":
			p.AC = new([]string)
			dst = p.AC
		case "dependsOn":
			p.DependsOn = new([]string)
			dst = p.DependsOn
		case "routine":
			p.Routine = new(bool)
			dst = p.Routine
		default:
			return p, invalid("unknown field " + name)
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			return p, invalid("invalid " + name + ": " + err.Error())
		}
	}
	return p, nil
}

func (a *api) ancestors(c *gin.Context) {
	cards, err := a.st.Ancestors(c.Request.Context(), c.Param("key"))
	respond(a, c, http.StatusOK, cards, err)
}

func (a *api) tree(c *gin.Context) {
	node, err := a.st.Tree(c.Request.Context(), c.Param("key"))
	respond(a, c, http.StatusOK, node, err)
}

// fileTrees files card trees beneath :key, all or none; queue, false unless the person asks,
// queues the filed cards too. Each root takes card_file_tree's fields, so a proposal's JSON
// goes in as it is.
func (a *api) fileTrees(c *gin.Context) {
	var in struct {
		Roots []treeIn `json:"roots"`
		Queue bool     `json:"queue"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	ctx := c.Request.Context()
	parent, err := a.st.GetCard(ctx, c.Param("key"))
	if err != nil {
		a.fail(c, err)
		return
	}
	roots := make([]core.NewTree, 0, len(in.Roots))
	for _, r := range in.Roots {
		roots = append(roots, r.store())
	}
	nodes, err := a.st.FileTrees(ctx, parent.Repo, &parent.Key, roots, in.Queue, actor(c))
	respond(a, c, http.StatusCreated, gin.H{"roots": nodes}, err)
}

func (a *api) move(c *gin.Context) {
	var in struct {
		Before string `json:"before"`
		After  string `json:"after"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	cards, err := a.st.MoveCard(c.Request.Context(), c.Param("key"), core.Target{Before: in.Before, After: in.After}, actor(c))
	respond(a, c, http.StatusOK, cards, err)
}

// convert changes a card's type and reshapes the cards beneath it, or with dryRun only reports
// the changes it would make.
func (a *api) convert(c *gin.Context) {
	var in core.Convert
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	conv, err := a.st.ConvertCard(c.Request.Context(), c.Param("key"), in, actor(c))
	respond(a, c, http.StatusOK, conv, err)
}

type textBody struct {
	Text string `json:"text"`
}

func (a *api) comment(c *gin.Context) {
	var in textBody
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.st.Comment(c.Request.Context(), c.Param("key"), in.Text, actor(c))
	respond(a, c, http.StatusOK, card, err)
}

func (a *api) closeCard(c *gin.Context) {
	var in textBody
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	card, err := a.mc.CloseCard(c.Request.Context(), c.Param("key"), in.Text, actor(c))
	respond(a, c, http.StatusOK, card, err)
}

// closeMergedText is the close comment of a bulk close sent without one.
const closeMergedText = "Closed with every merged card from the board"

func (a *api) closeMerged(c *gin.Context) {
	var in textBody
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		in.Text = closeMergedText
	}
	cards, err := a.st.CloseMerged(c.Request.Context(), c.Param("hash"), in.Text, actor(c))
	respond(a, c, http.StatusOK, cards, err)
}

func (a *api) unblock(c *gin.Context) {
	var in struct {
		To   string `json:"to"`
		Text string `json:"text"`
	}
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	ctx := c.Request.Context()
	if in.To == "closed" && a.blockedLanded(ctx, c.Param("key")) {
		closed, err := a.st.CloseLanded(ctx, c.Param("key"), in.Text, actor(c))
		respond(a, c, http.StatusOK, closed.Card, err)
		return
	}
	card, err := a.st.Unblock(ctx, c.Param("key"), in.To, in.Text, actor(c))
	if err == nil {
		card = a.mc.RecordBase(ctx, card)
	}
	respond(a, c, http.StatusOK, card, err)
}

// blockedLanded reports whether key is blocked and, as mergecheck.Checker.BaseLanded says, a base whose
// trailer has landed: unblocking it to closed then keeps the cards stacked on it.
func (a *api) blockedLanded(ctx context.Context, key string) bool {
	card, err := a.st.GetCard(ctx, key)
	return err == nil && card.Status == "blocked" && a.mc.BaseLanded(ctx, key)
}

func (a *api) queue(c *gin.Context) {
	a.queueWith(c, a.st.QueueCard)
}

func (a *api) unqueue(c *gin.Context) {
	a.queueWith(c, a.st.UnqueueCard)
}

func (a *api) queueWith(c *gin.Context, fn func(context.Context, string, string, core.Actor) ([]core.Card, error)) {
	var in textBody
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	cards, err := fn(c.Request.Context(), c.Param("key"), in.Text, actor(c))
	respond(a, c, http.StatusOK, cards, err)
}
