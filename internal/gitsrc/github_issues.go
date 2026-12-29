// GitHub issues: listing a repository's, opening one, commenting on one and closing it.

package gitsrc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// The reasons CloseIssue closes an issue with, as GitHub names them.
const (
	CloseCompleted  = "completed"
	CloseNotPlanned = "not_planned"
)

// Issue is an issue or, with PullRequest set, a pull request; Body is GitHub's Markdown.
type Issue struct {
	Number      int
	Title, Body string
	URL         string
	Labels      []string
	PullRequest bool
	CreatedAt   time.Time
}

const (
	maxIssuePages   = 50 // bounds RepoIssues, in pages of 100
	maxCreatedPages = 20 // bounds IssuesCreatedSince, in pages of 30
)

type ghIssue struct {
	Number      int     `json:"number"`
	Title       string  `json:"title"`
	Body        *string `json:"body"`
	HTMLURL     string  `json:"html_url"`
	PullRequest *struct {
		URL string `json:"url"`
	} `json:"pull_request"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	CreatedAt time.Time `json:"created_at"`
}

func (i ghIssue) issue() Issue {
	is := Issue{Number: i.Number, Title: i.Title, URL: i.HTMLURL, PullRequest: i.PullRequest != nil, Labels: []string{}, CreatedAt: i.CreatedAt}
	if i.Body != nil {
		is.Body = *i.Body
	}
	for _, l := range i.Labels {
		is.Labels = append(is.Labels, l.Name)
	}
	return is
}

func (g *github) RepoIssues(ctx context.Context, token, fullName string) ([]Issue, error) {
	issues := []Issue{}
	// oldest first, so that an issue opened while paging hides no other
	q := url.Values{"state": {"open"}, "sort": {"created"}, "direction": {"asc"}, "per_page": {"100"}}
	err := g.eachIssue(ctx, token, fullName, q, maxIssuePages, func(i ghIssue) (bool, error) {
		issues = append(issues, i.issue())
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return issues, nil
}

func (g *github) IssuesCreatedSince(ctx context.Context, token, fullName string, since time.Time) ([]Issue, error) {
	issues := []Issue{}
	q := url.Values{"state": {"all"}, "sort": {"created"}, "direction": {"desc"}, "per_page": {"30"}}
	err := g.eachIssue(ctx, token, fullName, q, maxCreatedPages, func(i ghIssue) (bool, error) {
		if i.CreatedAt.IsZero() {
			return false, readErr(ReasonUnsupported) // its place is unknown: the list cannot be cut there
		}
		if i.CreatedAt.Before(since) {
			return false, nil
		}
		issues = append(issues, i.issue())
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return issues, nil
}

// eachIssue calls fn with each issue of fullName that q selects, in q's order, until fn answers
// false or an error; too_large past maxPages pages.
func (g *github) eachIssue(ctx context.Context, token, fullName string, q url.Values, maxPages int, fn func(ghIssue) (bool, error)) error {
	base, ok := g.fullNameBase(fullName)
	if !ok {
		return readErr(ReasonUnsupported)
	}
	u := base + "/issues?" + q.Encode()
	for page := 0; u != ""; page++ {
		if page == maxPages {
			return readErr(ReasonTooLarge)
		}
		body, next, found, err := g.fetch(ctx, Source{Token: token}, u, "application/vnd.github+json", false)
		if err != nil {
			return err
		}
		if !found {
			return readErr(ReasonNotFound)
		}
		var list []ghIssue
		if json.Unmarshal(body, &list) != nil {
			return readErr(ReasonUnsupported)
		}
		for _, i := range list {
			if more, err := fn(i); err != nil || !more {
				return err
			}
		}
		u = next
	}
	return nil
}

func (g *github) CreateIssue(ctx context.Context, token, fullName, title, body string) (Issue, error) {
	base, ok := g.fullNameBase(fullName)
	if !ok {
		return Issue{}, readErr(ReasonUnsupported)
	}
	data, err := g.sendRead(ctx, token, http.MethodPost, base+"/issues", map[string]string{"title": title, "body": body})
	if err != nil {
		return Issue{}, err
	}
	var is ghIssue
	if json.Unmarshal(data, &is) != nil || is.Number <= 0 || !httpsURL(is.HTMLURL) {
		g.logger.Debug().Str("repo", fullName).Msg("github answered a created issue without its number or URL")
		return Issue{}, readErr(ReasonNetwork)
	}
	return is.issue(), nil
}

// httpsURL reports whether s is an absolute https URL.
func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// issueURL returns the API URL of issue number of fullName.
func (g *github) issueURL(fullName string, number int) (string, bool) {
	base, ok := g.fullNameBase(fullName)
	if !ok || number <= 0 {
		return "", false
	}
	return base + "/issues/" + strconv.Itoa(number), true
}

func (g *github) IssueOpen(ctx context.Context, token, fullName string, number int) (bool, error) {
	u, ok := g.issueURL(fullName, number)
	if !ok {
		return false, readErr(ReasonUnsupported)
	}
	body, _, found, err := g.fetch(ctx, Source{Token: token}, u, "application/vnd.github+json", false)
	if err != nil {
		return false, err
	}
	if !found {
		return false, readErr(ReasonNotFound)
	}
	var is struct {
		State string `json:"state"`
	}
	if json.Unmarshal(body, &is) != nil || is.State == "" {
		return false, readErr(ReasonUnsupported)
	}
	return is.State == "open", nil
}

func (g *github) CommentIssue(ctx context.Context, token, fullName string, number int, body string) error {
	u, ok := g.issueURL(fullName, number)
	if !ok {
		return readErr(ReasonUnsupported)
	}
	return g.send(ctx, token, http.MethodPost, u+"/comments", map[string]string{"body": body})
}

func (g *github) CloseIssue(ctx context.Context, token, fullName string, number int, reason string) error {
	u, ok := g.issueURL(fullName, number)
	if !ok || reason != CloseCompleted && reason != CloseNotPlanned {
		return readErr(ReasonUnsupported)
	}
	return g.send(ctx, token, http.MethodPatch, u, map[string]string{"state": "closed", "state_reason": reason})
}
