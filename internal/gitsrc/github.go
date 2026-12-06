package gitsrc

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

const defaultAPI = "https://api.github.com"

// ParseAPIBase checks a GitHub REST API base URL, such as https://ghe.example.com/api/v3, and
// returns it without its trailing slashes; "" is api.github.com. It must be an absolute http(s)
// URL with a host and no credentials, query or fragment.
func ParseAPIBase(s string) (string, error) {
	if s == "" {
		return defaultAPI, nil
	}
	u, err := url.Parse(s)
	switch {
	case err != nil:
		return "", err
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("%q must be an http:// or https:// URL", s)
	case u.User != nil:
		return "", fmt.Errorf("%q must not carry credentials", u.Redacted())
	case u.Hostname() == "":
		return "", fmt.Errorf("%q has no host", s)
	case u.RawQuery != "" || u.ForceQuery || strings.Contains(s, "#"):
		return "", fmt.Errorf("%q must not carry a query or fragment", s)
	}
	return strings.TrimRight(s, "/"), nil
}

// maxBody bounds one API response (a .cardout.yaml or a page of 100 commits).
const maxBody = 8 << 20

// maxCached and maxCachedBytes bound the ETag cache by entries and by bytes; a new entry past
// either evicts the least recently used ones.
const (
	maxCached      = 512
	maxCachedBytes = 32 << 20
)

// maxCommitPages bounds Commits and Range to 50 pages of 100.
const maxCommitPages = 50

// github reads github.com repositories through the REST API.
type github struct {
	hc     *http.Client
	api    string // API base URL; tests point it at an httptest server
	logger zerolog.Logger

	mu      sync.Mutex
	etags   *etagCache           // cacheKey(request URL, token) -> last 200 response
	backoff map[string]time.Time // tokenKey(token) -> no requests before this time
	now     func() time.Time
}

type cached struct {
	url  string
	etag string
	body []byte
	next string
}

// etagCache is an LRU of responses bounded by entries and by the bytes they hold.
type etagCache struct {
	maxBytes int
	size     int
	order    *list.List               // of *etagEntry, most recently used first
	index    map[string]*list.Element // key -> its element in order
}

type etagEntry struct {
	key string
	cached
}

func (e *etagEntry) bytes() int {
	return len(e.key) + len(e.url) + len(e.etag) + len(e.body) + len(e.next)
}

func newETagCache() *etagCache {
	return &etagCache{maxBytes: maxCachedBytes, order: list.New(), index: map[string]*list.Element{}}
}

func (c *etagCache) len() int { return c.order.Len() }

// get returns key's entry and marks it the most recently used.
func (c *etagCache) get(key string) (cached, bool) {
	el, ok := c.index[key]
	if !ok {
		return cached{}, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*etagEntry).cached, true
}

// put stores v under key, evicting the least recently used entries to stay within the bounds;
// a v larger than the byte bound is not kept.
func (c *etagCache) put(key string, v cached) {
	if el, ok := c.index[key]; ok {
		c.remove(el)
	}
	e := &etagEntry{key: key, cached: v}
	n := e.bytes()
	if n > c.maxBytes {
		return
	}
	for c.order.Len() > 0 && (c.size+n > c.maxBytes || c.order.Len() >= maxCached) {
		c.remove(c.order.Back())
	}
	c.index[key] = c.order.PushFront(e)
	c.size += n
}

func (c *etagCache) remove(el *list.Element) {
	e := c.order.Remove(el).(*etagEntry)
	delete(c.index, e.key)
	c.size -= e.bytes()
}

// newGitHub reads through a copy of hc that follows redirects only to the API host.
func newGitHub(hc *http.Client, api string, logger zerolog.Logger) *github {
	api = strings.TrimRight(api, "/")
	c := *hc
	if u, err := url.Parse(api); err == nil {
		c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != u.Scheme || req.URL.Host != u.Host {
				return errRedirect
			}
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		}
	}
	return &github{hc: &c, api: api, logger: logger, etags: newETagCache(), backoff: map[string]time.Time{}, now: time.Now}
}

var errRedirect = errors.New("redirect to another host refused")

func (g *github) Probe(ctx context.Context, src Source) (string, error) {
	base, err := g.repoBase(src)
	if err != nil {
		return "", err
	}
	body, _, found, err := g.get(ctx, src, base, "application/vnd.github+json")
	if err != nil {
		return "", err
	}
	if !found {
		return "", readErr(ReasonNotFound)
	}
	var repo struct {
		DefaultBranch string `json:"default_branch"`
	}
	if json.Unmarshal(body, &repo) != nil || repo.DefaultBranch == "" {
		return "", readErr(ReasonUnsupported)
	}
	return repo.DefaultBranch, nil
}

func (g *github) Head(ctx context.Context, src Source, branch string) (string, error) {
	base, err := g.repoBase(src)
	if err != nil {
		return "", err
	}
	if !validBranch(branch) {
		return "", readErr(ReasonUnsupported)
	}
	body, _, found, err := g.get(ctx, src, base+"/commits/"+escapePath(branch), "application/vnd.github.sha")
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(string(body))
	if !found || sha == "" {
		return "", readErr(ReasonNotFound)
	}
	return sha, nil
}

func (g *github) ReadFile(ctx context.Context, src Source, branch, path string) ([]byte, error) {
	base, err := g.repoBase(src)
	if err != nil {
		return nil, err
	}
	if !validBranch(branch) {
		return nil, readErr(ReasonUnsupported)
	}
	u := base + "/contents/" + escapePath(path) + "?ref=" + url.QueryEscape(branch)
	body, _, found, err := g.get(ctx, src, u, "application/vnd.github.raw+json")
	if err != nil || !found {
		return nil, err
	}
	return body, nil
}

func (g *github) Commits(ctx context.Context, src Source, branch, key string, since time.Time, cur Cursor) ([]Commit, Cursor, error) {
	base, err := g.repoBase(src)
	if err != nil {
		return nil, cur, err
	}
	if !validBranch(branch) || !trailerKeyPattern.MatchString(key) {
		return nil, cur, readErr(ReasonUnsupported)
	}
	q := url.Values{"sha": {branch}, "per_page": {"100"}}
	if bound := scanBound(since, cur); !bound.IsZero() {
		q.Set("since", bound.UTC().Format(time.RFC3339))
	}
	var cs []Commit
	for u, page := base+"/commits?"+q.Encode(), 0; u != ""; page++ {
		if page == maxCommitPages {
			return nil, cur, readErr(ReasonTooLarge)
		}
		body, next, found, err := g.get(ctx, src, u, "application/vnd.github+json")
		if err != nil {
			return nil, cur, err
		}
		if !found {
			return nil, cur, readErr(ReasonNotFound)
		}
		var page []ghCommit
		if json.Unmarshal(body, &page) != nil {
			return nil, cur, readErr(ReasonUnsupported)
		}
		reached := false
		for _, p := range page {
			if p.SHA == cur.SHA {
				reached = true
				break
			}
			cs = append(cs, p.commit(key))
		}
		if reached {
			break
		}
		u = next
	}
	cs, next := afterCursor(cs, cur)
	return cs, next, nil
}

func (g *github) Range(ctx context.Context, src Source, base, branch, key string) ([]Commit, error) {
	repo, err := g.repoBase(src)
	if err != nil {
		return nil, err
	}
	if !validBranch(branch) || !trailerKeyPattern.MatchString(key) || !shaPattern.MatchString(base) {
		return nil, readErr(ReasonUnsupported)
	}
	var cs []Commit
	for u, page := repo+"/compare/"+base+"..."+escapePath(branch)+"?per_page=100", 0; u != ""; page++ {
		if page == maxCommitPages {
			return nil, readErr(ReasonTooLarge)
		}
		body, next, found, err := g.get(ctx, src, u, "application/vnd.github+json")
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, readErr(ReasonNotFound)
		}
		var page struct {
			Commits []ghCommit `json:"commits"`
		}
		if json.Unmarshal(body, &page) != nil {
			return nil, readErr(ReasonUnsupported)
		}
		for _, p := range page.Commits {
			cs = append(cs, p.commit(key))
		}
		u = next
	}
	slices.Reverse(cs) // compare lists oldest first
	return cs, nil
}

type ghCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message   string `json:"message"`
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
}

func (p ghCommit) commit(key string) Commit {
	return Commit{SHA: p.SHA, Trailers: parseTrailers(p.Commit.Message, key), At: p.Commit.Committer.Date}
}

// repoBase returns the API URL of src's repository: {api}/repos/{owner}/{repo}.
func (g *github) repoBase(src Source) (string, error) {
	u, err := url.Parse(src.URL)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") {
		return "", readErr(ReasonUnsupported)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", readErr(ReasonUnsupported)
	}
	return g.api + "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]), nil
}

func escapePath(p string) string {
	parts := strings.Split(strings.TrimLeft(p, "/"), "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// tokenKey is a SHA-256 fingerprint of token, "" for anonymous.
func tokenKey(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// cacheKey keeps one ETag entry per repository endpoint, page and token: the commits window
// (since) and the compare base change between calls, so they are not part of the key.
func cacheKey(u, token string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u + " " + tokenKey(token)
	}
	q := p.Query()
	q.Del("since")
	p.RawQuery = q.Encode()
	if before, _, ok := strings.Cut(p.Path, "/compare/"); ok {
		p.Path = before + "/compare"
		p.RawPath = ""
	}
	return p.String() + " " + tokenKey(token)
}

var linkNext = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// newAPIRequest builds a GitHub API request accepting accept, authorised by token when set.
func newAPIRequest(ctx context.Context, method, u, accept, token string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, nil
}

// closeBody drains what is left of a response body, so its connection can be reused, and
// closes it. The answer has already been read or judged by its status, so neither the drain
// nor the close has an error worth reporting.
func closeBody(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxBody))
	_ = body.Close()
}

// get fetches u, revalidating a cached response with If-None-Match. found is false on 404 / 422
// (unknown path or ref) and on 409 (an empty repository); next is the Link rel="next" URL.
func (g *github) get(ctx context.Context, src Source, u, accept string) (body []byte, next string, found bool, err error) {
	return g.fetch(ctx, src, u, accept, true)
}

// fetch is get, caching the response only when cache is set.
func (g *github) fetch(ctx context.Context, src Source, u, accept string, cache bool) (body []byte, next string, found bool, err error) {
	key := cacheKey(u, src.Token)
	var prev cached
	g.mu.Lock()
	until := g.backoff[tokenKey(src.Token)]
	if cache {
		prev, _ = g.etags.get(key)
	}
	g.mu.Unlock()
	if prev.url != u {
		prev = cached{}
	}
	if g.now().Before(until) {
		return nil, "", false, &ReadError{Reason: ReasonRateLimited, Until: until}
	}

	req, err := newAPIRequest(ctx, http.MethodGet, u, accept, src.Token, nil)
	if err != nil {
		return nil, "", false, readErr(ReasonUnsupported)
	}
	if prev.etag != "" {
		req.Header.Set("If-None-Match", prev.etag)
	}
	resp, err := g.hc.Do(req)
	if err != nil {
		g.logger.Debug().Err(err).Str("url", u).Msg("github request failed")
		return nil, "", false, readErr(ReasonNetwork)
	}
	defer closeBody(resp.Body)

	switch {
	case resp.StatusCode == http.StatusNotModified && prev.etag != "":
		return prev.body, prev.next, true, nil
	case resp.StatusCode == http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err != nil {
			g.logger.Debug().Err(err).Str("url", u).Msg("github response unreadable")
			return nil, "", false, readErr(ReasonNetwork)
		}
		if len(body) > maxBody {
			g.logger.Debug().Str("url", u).Int("limit", maxBody).Msg("github response too large")
			return nil, "", false, readErr(ReasonTooLarge)
		}
		var next string
		if m := linkNext.FindStringSubmatch(resp.Header.Get("Link")); m != nil && strings.HasPrefix(m[1], g.api+"/") {
			next = m[1]
		}
		if etag := resp.Header.Get("ETag"); cache && etag != "" {
			g.mu.Lock()
			g.etags.put(key, cached{url: u, etag: etag, body: body, next: next})
			g.mu.Unlock()
		}
		return body, next, true, nil
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusUnprocessableEntity,
		resp.StatusCode == http.StatusConflict:
		return nil, "", false, nil
	case rateLimited(resp):
		return nil, "", false, g.limit(resp, src.Token)
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		g.logger.Debug().Int("status", resp.StatusCode).Str("url", u).Msg("github refused the request")
		return nil, "", false, readErr(ReasonAuth)
	default:
		g.logger.Debug().Int("status", resp.StatusCode).Str("url", u).Msg("github request failed")
		return nil, "", false, readErr(ReasonNetwork)
	}
}

// rateLimited reports whether resp is GitHub's rate-limit answer.
func rateLimited(resp *http.Response) bool {
	return resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "")
}

// limit backs token off until the rate limit resp names is over and returns the rate_limited error.
func (g *github) limit(resp *http.Response, token string) error {
	until := g.retryAt(resp.Header)
	now := g.now()
	g.mu.Lock()
	for k, t := range g.backoff {
		if !now.Before(t) {
			delete(g.backoff, k)
		}
	}
	g.backoff[tokenKey(token)] = until
	g.mu.Unlock()
	g.logger.Warn().Int("status", resp.StatusCode).Bool("token", token != "").Time("until", until).
		Msg("github rate limit: backing off")
	return &ReadError{Reason: ReasonRateLimited, Until: until}
}

// retryAt reads Retry-After (seconds) or X-RateLimit-Reset (epoch seconds); one minute when neither is usable.
func (g *github) retryAt(h http.Header) time.Time {
	now := g.now()
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s > 0 {
		return now.Add(time.Duration(s) * time.Second)
	}
	if s, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		if t := time.Unix(s, 0); t.After(now) {
			return t
		}
	}
	return now.Add(time.Minute)
}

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
	// UserInstallations returns the GitHub App installations token's user can reach
	// (GET /user/installations, a GitHub App user token); too_large past 50 pages.
	UserInstallations(ctx context.Context, token string) ([]UserInstallation, error)
	// OrgAdmin reports whether token's user is an active admin of organization org
	// (GET /user/memberships/orgs/{org}); false when they are not a member.
	OrgAdmin(ctx context.Context, token, org string) (bool, error)
}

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

// NewGitHubAPI returns a GitHubAPI on the API at base ("" for api.github.com) through hc
// (nil uses a client with a 60 s timeout).
func NewGitHubAPI(hc *http.Client, base string, logger zerolog.Logger) GitHubAPI {
	hc = orDefaultClient(hc)
	if base == "" {
		base = defaultAPI
	}
	return newGitHub(hc, base, logger)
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

// loginPattern is a GitHub login: 1 to 39 letters, digits and single hyphens, not at either end.
var loginPattern = regexp.MustCompile(`^[A-Za-z0-9](?:-?[A-Za-z0-9]){0,38}$`)

// user reads the profile at url.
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

// fullNameBase returns the API URL of the repository fullName ("owner/name").
func (g *github) fullNameBase(fullName string) (string, bool) {
	owner, name, ok := strings.Cut(fullName, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", false
	}
	return g.api + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name), true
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

// send makes one write request with a JSON payload; any 2xx answer succeeds. Failures are
// ReadErrors as fetch returns them: 404 and 410 not_found, 422 unsupported.
func (g *github) send(ctx context.Context, token, method, u string, payload any) error {
	g.mu.Lock()
	until := g.backoff[tokenKey(token)]
	g.mu.Unlock()
	if g.now().Before(until) {
		return &ReadError{Reason: ReasonRateLimited, Until: until}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return readErr(ReasonUnsupported)
	}
	req, err := newAPIRequest(ctx, method, u, "application/vnd.github+json", token, bytes.NewReader(data))
	if err != nil {
		return readErr(ReasonUnsupported)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.hc.Do(req)
	if err != nil {
		g.logger.Debug().Err(err).Str("method", method).Str("url", u).Msg("github request failed")
		return readErr(ReasonNetwork)
	}
	closeBody(resp.Body)
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case rateLimited(resp):
		return g.limit(resp, token)
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusGone:
		return readErr(ReasonNotFound)
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		g.logger.Debug().Int("status", resp.StatusCode).Str("method", method).Str("url", u).Msg("github refused the request")
		return readErr(ReasonAuth)
	case resp.StatusCode == http.StatusUnprocessableEntity:
		return readErr(ReasonUnsupported)
	default:
		g.logger.Debug().Int("status", resp.StatusCode).Str("method", method).Str("url", u).Msg("github request failed")
		return readErr(ReasonNetwork)
	}
}
