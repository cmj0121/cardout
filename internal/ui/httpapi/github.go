// The GitHub repo picker: listing the signed-in user's repositories and importing them.

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// githubTimeout caps one GitHub call of the repo picker: a list page, or one import item.
var githubTimeout = 20 * time.Second

const (
	importWorkers = 4
	maxImport     = 50
)

var fullNamePattern = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)

// picker lists the signed-in user's GitHub repositories and imports them linked to the account.
type picker struct {
	au     *auth.SignIn
	gh     gitsrc.GitHubAPI
	st     store.Store
	mc     *mergecheck.Checker
	logger zerolog.Logger
	api    *api // checks the caller may add repositories to the route's workspace
}

// signedIn returns the session's login and GitHub token, or answers 404 when sign-in is not
// configured and 401 without a session.
func (p *picker) signedIn(c *gin.Context) (login, token string, ok bool) {
	if p.au == nil || p.gh == nil {
		reqctx.ErrorJSON(c, http.StatusNotFound, string(core.NotFound), "GitHub sign-in is not configured")
		return "", "", false
	}
	var s core.Session
	var err error
	if v := p.au.SessionValue(c.Request); v == "" {
		err = &core.Error{Code: core.NotFound, Message: "no session"}
	} else if s, err = p.st.Session(c.Request.Context(), v); err == nil {
		token, err = p.st.SessionToken(c.Request.Context(), v)
	}
	if err != nil {
		p.au.Unauthorized(c, err)
		return "", "", false
	}
	return s.Login, token, true
}

type pickerRepo struct {
	FullName    string     `json:"fullName"`
	URL         string     `json:"url"`
	Private     bool       `json:"private"`
	Description string     `json:"description"`
	PushedAt    *time.Time `json:"pushedAt"`
	Imported    *string    `json:"imported"`
}

func (p *picker) list(c *gin.Context) {
	login, token, ok := p.signedIn(c)
	if !ok {
		return
	}
	page := 1
	if q := c.Query("page"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 1 {
			reqctx.ErrorJSON(c, http.StatusBadRequest, string(core.Invalid), "page must be a positive integer")
			return
		}
		page = n
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), githubTimeout)
	defer cancel()
	repos, next, err := p.gh.UserRepos(ctx, token, page)
	if err != nil {
		if e, ok := errors.AsType[*gitsrc.ReadError](err); ok && e.Reason == gitsrc.ReasonAuth {
			reqctx.ErrorJSON(c, http.StatusUnauthorized, "unauthorized", "sign in with GitHub")
			return
		}
		reqctx.Log(c.Request.Context(), &p.logger).Warn().Err(err).Str("login", login).Msg("github repository list failed")
		reqctx.ErrorJSON(c, http.StatusBadGateway, "unavailable", githubMessage(ctx, err))
		return
	}
	stored, err := p.st.ListRepos(ctx)
	if err != nil {
		reqctx.Log(c.Request.Context(), &p.logger).Error().Err(err).Msg("list repositories")
		reqctx.ErrorJSON(c, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	byURL := map[string]string{}
	for _, r := range stored {
		if r.URL != nil {
			byURL[*r.URL] = r.Hash
		}
	}
	out := make([]pickerRepo, 0, len(repos))
	for _, r := range repos {
		pr := pickerRepo{FullName: r.FullName, URL: r.URL, Private: r.Private, Description: r.Description}
		if !r.PushedAt.IsZero() {
			pr.PushedAt = &r.PushedAt
		}
		if u, err := core.ParseRepoURL(r.URL); err == nil {
			if hash, ok := byURL[u.Canonical]; ok {
				pr.Imported = &hash
			}
		}
		out = append(out, pr)
	}
	var nextPage *int
	if next > 0 {
		nextPage = &next
	}
	c.JSON(http.StatusOK, gin.H{"repos": out, "nextPage": nextPage})
}

// githubMessage describes a failed GitHub call made under ctx.
func githubMessage(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "GitHub did not answer in time"
	}
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		switch e.Reason {
		case gitsrc.ReasonNotFound, gitsrc.ReasonAuth:
			return "not found or no access"
		case gitsrc.ReasonRateLimited:
			return "GitHub rate limit reached; try again later"
		}
	}
	return "GitHub is unavailable"
}

type importResult struct {
	FullName string     `json:"fullName"`
	Status   string     `json:"status"` // "created" | "linked" | "exists" | "error"
	Repo     *core.Repo `json:"repo"`
	Message  *string    `json:"message"`
}

func (p *picker) importRepos(c *gin.Context) {
	login, token, ok := p.signedIn(c)
	if !ok {
		return
	}
	var in struct {
		Repos []string `json:"repos"`
	}
	err := reqctx.Bind(c, &in)
	if err == nil {
		err = validImport(in.Repos)
	}
	if err != nil {
		reqctx.ErrorJSON(c, http.StatusBadRequest, string(core.Invalid), err.Error())
		return
	}
	// the repos go to the route's workspace, which the request is scoped to
	if err := p.api.manages(c.Request.Context(), c, routeSlug(c)); err != nil {
		p.api.fail(c, err)
		return
	}
	ctx, cancel := reqctx.UntilStop(c.Request.Context())
	defer cancel()
	pending := p.api.review.Needs(c)
	results := make([]importResult, len(in.Repos))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(importWorkers, len(in.Repos)) {
		wg.Go(func() {
			for i := range jobs {
				results[i] = p.importOne(ctx, login, token, in.Repos[i], pending)
			}
		})
	}
	for i := range in.Repos {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	c.JSON(http.StatusOK, gin.H{"results": results})
	var names, urls []string
	for _, r := range results {
		if r.Status == "created" || r.Status == "linked" {
			p.mc.ReadLater(r.Repo.Hash)
		}
		switch {
		case r.Status != "created":
		case r.Repo.ReviewRequested:
			urls = append(urls, core.Deref(r.Repo.URL))
		default:
			names = append(names, r.Repo.Name)
		}
	}
	p.api.alertRepos(c, names, urls)
}

// validImport checks 1–maxImport distinct owner/name entries.
func validImport(names []string) error {
	if len(names) == 0 || len(names) > maxImport {
		return reqctx.Invalid("repos must list 1 to " + strconv.Itoa(maxImport) + " repositories")
	}
	seen := map[string]bool{}
	for _, n := range names {
		if !fullNamePattern.MatchString(n) {
			return reqctx.Invalid("invalid repository " + strconv.Quote(n) + ": expected owner/name")
		}
		if seen[strings.ToLower(n)] {
			return reqctx.Invalid("repository " + n + " is listed twice")
		}
		seen[strings.ToLower(n)] = true
	}
	return nil
}

// importOne checks that token reaches fullName, then creates it linked to login, or finds
// the repo that already has its URL and links it to login when it has no token at all. One it
// creates waits for a CardOut admin's approval when pending.
func (p *picker) importOne(parent context.Context, login, token, fullName string, pending bool) importResult {
	ctx, cancel := context.WithTimeout(parent, githubTimeout)
	defer cancel()
	res := importResult{FullName: fullName, Status: "error"}
	fail := func(msg string) importResult {
		res.Message = &msg
		return res
	}
	if _, err := p.gh.RepoInfo(ctx, token, fullName); err != nil {
		ev := reqctx.Log(parent, &p.logger).Warn()
		if ctx.Err() != nil {
			ev = reqctx.Log(parent, &p.logger).Debug()
		}
		ev = ev.Str("repo", fullName).Str("login", login)
		if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
			ev = ev.Str("reason", e.Reason)
		} else {
			ev = ev.Err(err)
		}
		ev.Msg("github import: repository not readable")
		return fail(githubMessage(ctx, err))
	}
	u, err := core.ParseRepoURL("https://github.com/" + fullName)
	var repo core.Repo
	if err == nil {
		repo, err = p.st.CreateRepo(ctx, core.NewRepo{URL: u.Canonical, TokenLogin: &login, Pending: pending})
	}
	if err == nil {
		res.Status, res.Repo = "created", &repo
		return res
	}
	e, ok := errors.AsType[*core.Error](err)
	if ok && e.Code == core.Conflict {
		existing, found, lerr := repoByURL(ctx, p.st, u.Canonical)
		if lerr == nil && found && existing.TokenSource == core.TokenNone {
			existing, lerr = p.st.UpdateRepo(ctx, existing.Hash, core.RepoPatch{SetTokenLogin: true, TokenLogin: login, CheckedURL: &u.Canonical})
			if lerr == nil {
				res.Status, res.Repo = "linked", &existing
				return res
			}
		} else if lerr == nil && found {
			res.Status, res.Repo = "exists", &existing
			return res
		}
		if lerr != nil {
			err = lerr
			e, ok = errors.AsType[*core.Error](err)
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fail("timed out")
	}
	if ok {
		return fail(e.Message)
	}
	reqctx.Log(parent, &p.logger).Error().Err(err).Str("repo", fullName).Msg("github import failed")
	return fail("internal error")
}

// linkLogin links repository :hash, a github.com repo without a token of its own, to the
// signed-in account once its token reads the repository, then reads it again at once. For a
// repository no CardOut admin approved it asks GitHub nothing and reads nothing: the link is
// stored unchecked, and the first read after the approval says whether the sign-in reaches it.
// Only a browser session reaches it; the token never leaves the server.
func (p *picker) linkLogin(c *gin.Context) {
	login, token, ok := p.signedIn(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), mergecheck.Timeout)
	defer cancel()
	hash := c.Param("hash")
	repo, err := store.FindRepo(ctx, p.st, hash)
	if err != nil {
		p.fail(c, err)
		return
	}
	var u core.RepoURL
	if repo.URL != nil {
		u, err = core.ParseRepoURL(*repo.URL)
	}
	if repo.URL == nil || err != nil || !u.GitHub {
		p.fail(c, reqctx.Invalid("only a github.com repository reads with a GitHub sign-in"))
		return
	}
	if repo.TokenSource == core.TokenFromRepo {
		p.fail(c, &core.Error{Code: core.Conflict, Message: "repository " + hash + " has its own token; remove it before using a GitHub sign-in"})
		return
	}
	if core.CheckReview(hash, repo.Review) == nil && !p.signInReads(ctx, c, login, token, hash, u.Owner+"/"+u.Name) {
		return
	}
	repo, err = p.st.UpdateRepo(ctx, hash, core.RepoPatch{SetTokenLogin: true, TokenLogin: login, CheckedURL: repo.URL})
	if err != nil {
		p.fail(c, err)
		return
	}
	reqctx.Log(c.Request.Context(), &p.logger).Info().Str("repo", hash).Str("login", login).Msg("repository linked to a GitHub sign-in")
	repo, err = p.mc.ReadNow(ctx, repo)
	if err != nil {
		p.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, repo)
}

// signInReads answers and reports false unless token, login's sign-in, reads fullName, the GitHub
// repository of hash.
func (p *picker) signInReads(ctx context.Context, c *gin.Context, login, token, hash, fullName string) bool {
	gctx, gcancel := context.WithTimeout(ctx, githubTimeout)
	defer gcancel()
	_, err := p.gh.RepoInfo(gctx, token, fullName)
	if err != nil {
		ev := reqctx.Log(c.Request.Context(), &p.logger).Warn().Str("repo", hash).Str("login", login)
		e, ok := errors.AsType[*gitsrc.ReadError](err)
		if ok {
			ev = ev.Str("reason", e.Reason)
		} else {
			ev = ev.Err(err)
		}
		ev.Msg("link sign-in: repository not readable")
		msg := "your GitHub sign-in cannot read " + fullName + ": " + githubMessage(gctx, err)
		if ok && (e.Reason == gitsrc.ReasonNotFound || e.Reason == gitsrc.ReasonAuth) {
			p.fail(c, reqctx.Invalid(msg))
		} else {
			p.fail(c, &reqctx.UnavailableError{Msg: msg})
		}
	}
	return err == nil
}

func (p *picker) fail(c *gin.Context, err error) {
	reqctx.Fail(c, &p.logger, err)
}
