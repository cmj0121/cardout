// The reader of GitHub repositories over the REST API: probe, head, files and commits.

package gitsrc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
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
	obs     Observer // never holds a nil func
}

// newGitHub reads through a copy of hc that follows redirects only to the API host.
func newGitHub(hc *http.Client, api string, logger zerolog.Logger, opts ...Option) *github {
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
	g := &github{hc: &c, api: api, logger: logger, etags: newETagCache(), backoff: map[string]time.Time{}, now: time.Now,
		obs: Observer{APIError: func(string) {}, RateLimitPause: func() {}}}
	for _, opt := range opts {
		opt(g)
	}
	return g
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

// fullNameBase returns the API URL of the repository fullName ("owner/name").
func (g *github) fullNameBase(fullName string) (string, bool) {
	owner, name, ok := strings.Cut(fullName, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", false
	}
	return g.api + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name), true
}

func escapePath(p string) string {
	parts := strings.Split(strings.TrimLeft(p, "/"), "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}
