// Importing a repository's open GitHub issues as cards.

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// issuesTimeout caps listing a repository's open issues, every page included.
var issuesTimeout = 60 * time.Second

// issueImporter files a repository's open GitHub issues as cards, for a signed-in person only.
type issueImporter struct {
	*api
	au *auth.SignIn
	gh gitsrc.GitHubAPI
}

// importIssues reads the repository's open issues with the token repocreds.Picker picks for it (the
// workspace installation's, its own, or the account's it borrows) and files each issue no card
// links to yet. It needs a browser session: an MCP client or an agent has none, so it cannot
// import.
func (p *issueImporter) importIssues(c *gin.Context) {
	if p.au == nil || p.gh == nil {
		reqctx.ErrorJSON(c, http.StatusNotFound, string(core.NotFound), "GitHub sign-in is not configured")
		return
	}
	s, err := p.au.Current(c.Request)
	if err != nil {
		p.au.Unauthorized(c, err)
		return
	}
	ctx := c.Request.Context()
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
	if repo.URL == nil || err != nil || !u.GitHub || u.Owner == "" {
		reqctx.ErrorJSON(c, http.StatusBadRequest, string(core.Invalid), "only a repository on github.com has GitHub issues to import")
		return
	}
	ctx = store.ReadOf(ctx, repo) // its issues are filed only while it is the repository read
	token, inst, err := p.creds.TokenOf(ctx, hash, u)
	if _, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		reqctx.ErrorJSON(c, http.StatusBadGateway, "unavailable", issuesMessage(ctx, err))
		return
	}
	if err != nil {
		p.fail(c, err)
		return
	}
	if token == "" {
		reqctx.ErrorJSON(c, http.StatusConflict, string(core.Conflict),
			"this repository has no GitHub token: add one under Source, or sign in with GitHub to lend it yours")
		return
	}
	lctx, cancel := context.WithTimeout(ctx, issuesTimeout)
	defer cancel()
	issues, err := p.gh.RepoIssues(lctx, token, u.Owner+"/"+u.Name)
	if err != nil {
		p.creds.RateLimited(inst, err)
		ev := reqctx.Log(c.Request.Context(), &p.logger).Warn().Str("repo", hash).Str("login", s.Login)
		if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
			ev = ev.Str("reason", e.Reason)
		} else {
			ev = ev.Err(err)
		}
		ev.Msg("github issue import: issues not readable")
		reqctx.ErrorJSON(c, http.StatusBadGateway, "unavailable", issuesMessage(lctx, err))
		return
	}
	in := make([]core.NewIssue, 0, len(issues))
	for _, i := range issues {
		if !i.PullRequest {
			in = append(in, issueCard(i))
		}
	}
	out, err := p.st.ImportIssues(ctx, hash, in, core.Actor{Kind: "human", Name: s.Login})
	if err != nil {
		p.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// issuesMessage says in plain words why the issues of a repository could not be read under ctx.
func issuesMessage(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "GitHub did not answer in time"
	}
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		switch e.Reason {
		case gitsrc.ReasonAuth:
			return "GitHub refused the repository's token: replace it under Source, or sign in with GitHub again"
		case gitsrc.ReasonNotFound:
			return "GitHub cannot find the repository, or its token has no access to it"
		case gitsrc.ReasonRateLimited:
			return "GitHub rate limit reached; try again later"
		case gitsrc.ReasonTooLarge:
			return "the repository has too many open issues to import at once"
		}
	}
	return "GitHub is unavailable"
}

var htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

// issueCard maps an issue onto a card: the title as subject, the body as summary, bug when
// it carries a bug label and task otherwise, each cut to the card's limits, with the marker of the
// card it was created for, if any.
func issueCard(i gitsrc.Issue) core.NewIssue {
	subject := strings.Join(strings.Fields(i.Title), " ")
	if subject == "" {
		subject = "Issue #" + strconv.Itoa(i.Number)
	}
	typ := "task"
	for _, l := range i.Labels {
		if strings.EqualFold(strings.TrimSpace(l), "bug") {
			typ = "bug"
			break
		}
	}
	key, nonce, _ := core.ParseIssueMarker(i.Body)
	return core.NewIssue{
		Issue:       core.Issue{Number: i.Number, URL: i.URL},
		Type:        typ,
		Subject:     cut(subject, core.MaxSubject),
		Summary:     cut(issueSummary(i.Body), core.MaxSummary),
		MarkerKey:   key,
		MarkerNonce: nonce,
		CreatedAt:   i.CreatedAt,
	}
}

// issueSummary turns an issue body into card Markdown: LF line ends, no HTML comments (the
// hidden notes of issue templates, which a card would show as text), no surrounding blanks.
func issueSummary(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = htmlComment.ReplaceAllString(body, "")
	return strings.TrimSpace(body)
}

// cut keeps the first max runes of s, ending in an ellipsis when it drops any.
func cut(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return strings.TrimSpace(string(r[:max-1])) + "…"
}
