// The GitHub calls beyond reading a repository: the GitHubAPI interface, users and their repositories.

package gitsrc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/rs/zerolog"
)

// GitHubAPI is the signed-in user's view of GitHub, apart from repository reads.
type GitHubAPI interface {
	// User returns the profile of token's user (GET /user).
	User(ctx context.Context, token string) (GitHubUser, error)
	// UserByLogin returns the public profile of the account named login (GET /users/{login}),
	// read with token ("" reads without one); not_found when there is none.
	UserByLogin(ctx context.Context, token, login string) (GitHubUser, error)
	// UserEmails returns the email addresses of token's user (GET /user/emails, scope user:email).
	UserEmails(ctx context.Context, token string) ([]GitHubEmail, error)
	// UserRepos returns one page (from 1) of the repositories token's user owns, collaborates on
	// or reaches through an organization, most recently pushed first, and the next page (0 = none).
	UserRepos(ctx context.Context, token string, page int) ([]UserRepo, int, error)
	// RepoInfo returns the repository fullName ("owner/name") as token sees it; not_found when
	// it is missing or token has no access.
	RepoInfo(ctx context.Context, token, fullName string) (UserRepo, error)
	// IssueOpen reports whether issue number of the repository fullName is open; not_found when
	// it is missing or token has no access.
	IssueOpen(ctx context.Context, token, fullName string, number int) (bool, error)
	// CommentIssue adds a comment with Markdown body to issue number of fullName.
	CommentIssue(ctx context.Context, token, fullName string, number int, body string) error
	// CloseIssue closes issue number of fullName with reason CloseCompleted or CloseNotPlanned.
	CloseIssue(ctx context.Context, token, fullName string, number int, reason string) error
	// RepoIssues returns the open issues of the repository fullName ("owner/name"), pull requests
	// included and marked, oldest first; not_found when it is missing or token has no access, and
	// too_large past maxIssuePages pages.
	RepoIssues(ctx context.Context, token, fullName string) ([]Issue, error)
	// CreateIssue opens an issue. rate_limited, auth, not_found (404, 410: issues are off) and unsupported (422) mean
	// none was made; network (no answer, 5xx, an unreadable or oversized 2xx) means one may have been.
	CreateIssue(ctx context.Context, token, fullName, title, body string) (Issue, error)
	// IssuesCreatedSince returns the issues, open and closed, created at or after since, newest first,
	// pull requests marked; too_large past 20 pages of 30.
	IssuesCreatedSince(ctx context.Context, token, fullName string, since time.Time) ([]Issue, error)
	// UserInstallations returns the GitHub App installations token's user can reach
	// (GET /user/installations, a GitHub App user token); too_large past 50 pages.
	UserInstallations(ctx context.Context, token string) ([]UserInstallation, error)
	// OrgAdmin reports whether token's user is an active admin of organization org
	// (GET /user/memberships/orgs/{org}); false when they are not a member.
	OrgAdmin(ctx context.Context, token, org string) (bool, error)
}

// NewGitHubAPI returns a GitHubAPI on the API at base ("" for api.github.com) through hc
// (nil uses a client with a 60 s timeout).
func NewGitHubAPI(hc *http.Client, base string, logger zerolog.Logger, opts ...Option) GitHubAPI {
	hc = orDefaultClient(hc)
	if base == "" {
		base = defaultAPI
	}
	return newGitHub(hc, base, logger, opts...)
}

// GitHubUser is a GitHub profile; Name is empty when the user set none.
type GitHubUser struct {
	ID                     int64 // GitHub's numeric user id, which a rename keeps
	Login, Name, AvatarURL string
}

// GitHubEmail is one email address of a GitHub user; Verified is GitHub's own verification.
type GitHubEmail struct {
	Email    string
	Verified bool
}

func (g *github) User(ctx context.Context, token string) (GitHubUser, error) {
	return g.user(ctx, token, g.api+"/user")
}

func (g *github) UserByLogin(ctx context.Context, token, login string) (GitHubUser, error) {
	if !loginPattern.MatchString(login) {
		return GitHubUser{}, readErr(ReasonNotFound)
	}
	return g.user(ctx, token, g.api+"/users/"+login)
}

// loginPattern is what may be a GitHub login: 1 to 39 letters, digits, hyphens and underscores. An
// enterprise's managed users are named name_shortcode, and old accounts have hyphens at an end or
// in a row. None of these characters can change the request's path.
var loginPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,39}$`)

// user reads the profile at url, uncached.
func (g *github) user(ctx context.Context, token, url string) (GitHubUser, error) {
	body, _, found, err := g.fetch(ctx, Source{Token: token}, url, "application/vnd.github+json", false)
	if err != nil {
		return GitHubUser{}, err
	}
	if !found {
		return GitHubUser{}, readErr(ReasonNotFound)
	}
	var u struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
	}
	if json.Unmarshal(body, &u) != nil || u.Login == "" || u.ID <= 0 {
		return GitHubUser{}, readErr(ReasonUnsupported)
	}
	return GitHubUser{ID: u.ID, Login: u.Login, Name: u.Name, AvatarURL: u.AvatarURL}, nil
}

func (g *github) UserEmails(ctx context.Context, token string) ([]GitHubEmail, error) {
	body, _, found, err := g.fetch(ctx, Source{Token: token}, g.api+"/user/emails?per_page=100", "application/vnd.github+json", false)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, readErr(ReasonNotFound)
	}
	var list []struct {
		Email    string `json:"email"`
		Verified bool   `json:"verified"`
	}
	if json.Unmarshal(body, &list) != nil {
		return nil, readErr(ReasonUnsupported)
	}
	out := make([]GitHubEmail, 0, len(list))
	for _, e := range list {
		out = append(out, GitHubEmail{Email: e.Email, Verified: e.Verified})
	}
	return out, nil
}

// UserRepo is a GitHub repository as the repo picker lists it; PushedAt is zero when never pushed.
type UserRepo struct {
	FullName, URL, Description string
	Private                    bool
	PushedAt                   time.Time
}

type ghRepo struct {
	FullName    string    `json:"full_name"`
	HTMLURL     string    `json:"html_url"`
	Description *string   `json:"description"`
	Private     bool      `json:"private"`
	PushedAt    time.Time `json:"pushed_at"`
}

func (r ghRepo) userRepo() UserRepo {
	u := UserRepo{FullName: r.FullName, URL: r.HTMLURL, Private: r.Private, PushedAt: r.PushedAt}
	if r.Description != nil {
		u.Description = *r.Description
	}
	return u
}

func (g *github) UserRepos(ctx context.Context, token string, page int) ([]UserRepo, int, error) {
	q := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(max(page, 1))}, "sort": {"pushed"},
		"affiliation": {"owner,collaborator,organization_member"}}
	body, next, found, err := g.fetch(ctx, Source{Token: token}, g.api+"/user/repos?"+q.Encode(), "application/vnd.github+json", false)
	if err != nil {
		return nil, 0, err
	}
	if !found {
		return nil, 0, readErr(ReasonNotFound)
	}
	var list []ghRepo
	if json.Unmarshal(body, &list) != nil {
		return nil, 0, readErr(ReasonUnsupported)
	}
	repos := make([]UserRepo, 0, len(list))
	for _, r := range list {
		repos = append(repos, r.userRepo())
	}
	nextPage := 0
	if u, err := url.Parse(next); next != "" && err == nil {
		if n, err := strconv.Atoi(u.Query().Get("page")); err == nil && n > 0 {
			nextPage = n
		}
	}
	return repos, nextPage, nil
}

func (g *github) RepoInfo(ctx context.Context, token, fullName string) (UserRepo, error) {
	u, ok := g.fullNameBase(fullName)
	if !ok {
		return UserRepo{}, readErr(ReasonUnsupported)
	}
	body, _, found, err := g.fetch(ctx, Source{Token: token}, u, "application/vnd.github+json", false)
	if err != nil {
		return UserRepo{}, err
	}
	if !found {
		return UserRepo{}, readErr(ReasonNotFound)
	}
	var r ghRepo
	if json.Unmarshal(body, &r) != nil || r.FullName == "" {
		return UserRepo{}, readErr(ReasonUnsupported)
	}
	return r.userRepo(), nil
}
