// GitHub issues: listing a repository's open ones, commenting on one and closing it.

package gitsrc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// The reasons CloseIssue closes an issue with, as GitHub names them.
const (
	CloseCompleted  = "completed"
	CloseNotPlanned = "not_planned"
)

// Issue is an open issue or, with PullRequest set, an open pull request; Body is GitHub's Markdown.
type Issue struct {
	Number      int
	Title, Body string
	URL         string
	Labels      []string
	PullRequest bool
}

// maxIssuePages bounds RepoIssues to 50 pages of 100.
const maxIssuePages = 50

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
}

func (g *github) RepoIssues(ctx context.Context, token, fullName string) ([]Issue, error) {
	base, ok := g.fullNameBase(fullName)
	if !ok {
		return nil, readErr(ReasonUnsupported)
	}
	q := url.Values{"state": {"open"}, "per_page": {"100"}, "sort": {"created"}, "direction": {"asc"}}
	issues := []Issue{}
	u := base + "/issues?" + q.Encode()
	for page := 0; u != ""; page++ {
		if page == maxIssuePages {
			return nil, readErr(ReasonTooLarge)
		}
		body, next, found, err := g.fetch(ctx, Source{Token: token}, u, "application/vnd.github+json", false)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, readErr(ReasonNotFound)
		}
		var list []ghIssue
		if json.Unmarshal(body, &list) != nil {
			return nil, readErr(ReasonUnsupported)
		}
		for _, i := range list {
			is := Issue{Number: i.Number, Title: i.Title, URL: i.HTMLURL, PullRequest: i.PullRequest != nil, Labels: []string{}}
			if i.Body != nil {
				is.Body = *i.Body
			}
			for _, l := range i.Labels {
				is.Labels = append(is.Labels, l.Name)
			}
			issues = append(issues, is)
		}
		u = next
	}
	return issues, nil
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
