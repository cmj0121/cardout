package store

import (
	"net/url"
	"regexp"
	"strings"
)

// RepoURL is a parsed repository git URL.
type RepoURL struct {
	Canonical string // e.g. https://github.com/cmj0121/cardout
	Host      string // lower-case, no port
	Owner     string // first path segment (GitHub), "" when the path has more than 2 segments on other hosts
	Name      string // last path segment
	GitHub    bool   // Host == "github.com"
}

var (
	scpPattern     = regexp.MustCompile(`^git@([^/:]+):(.+)$`)
	hostPattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
	segmentPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)
)

// ParseRepoURL accepts https://, ssh://, and scp-style git@host:path URLs (optionally ending in .git or /).
// It rejects other schemes, file:// and local paths, userinfo other than "git@", queries and fragments,
// and paths with fewer than two segments. All of these fail with Invalid.
// Canonical form: "https://" + lower(host) + "/" + path without .git or a trailing "/"; when host == "github.com" the path is lowercased too.
func ParseRepoURL(raw string) (RepoURL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return RepoURL{}, fail(Invalid, "repository URL is required")
	}
	if len(raw) > 2000 {
		return RepoURL{}, badURL("it is longer than 2000 characters")
	}
	var host, path string
	if m := scpPattern.FindStringSubmatch(raw); m != nil && !strings.Contains(raw, "://") {
		host, path = m[1], m[2]
		if strings.ContainsAny(path, "?#") {
			return RepoURL{}, badURL("queries and fragments are not allowed")
		}
	} else {
		u, err := url.Parse(raw)
		if err != nil {
			return RepoURL{}, badURL("it does not parse")
		}
		if u.Scheme != "https" && u.Scheme != "ssh" {
			return RepoURL{}, badURL("use https://, ssh:// or git@host:owner/repo")
		}
		if u.User != nil {
			if _, hasPass := u.User.Password(); hasPass || u.User.Username() != "git" {
				return RepoURL{}, badURL("only the git@ user is allowed")
			}
		}
		if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
			return RepoURL{}, badURL("queries and fragments are not allowed")
		}
		host, path = u.Hostname(), u.Path
	}
	host = strings.ToLower(host)
	if !hostPattern.MatchString(host) {
		return RepoURL{}, badURL("bad host")
	}
	path = strings.Trim(path, "/")
	if strings.HasSuffix(strings.ToLower(path), ".git") {
		path = path[:len(path)-len(".git")]
	}
	segs := strings.Split(path, "/")
	if len(segs) < 2 {
		return RepoURL{}, badURL("the path needs an owner and a repository")
	}
	for _, s := range segs {
		if !segmentPattern.MatchString(s) || s == "." || s == ".." {
			return RepoURL{}, badURL("bad path segment")
		}
	}
	u := RepoURL{Host: host, GitHub: host == "github.com"}
	if u.GitHub {
		if len(segs) != 2 {
			return RepoURL{}, badURL("a GitHub URL is github.com/owner/repo")
		}
		for i := range segs {
			segs[i] = strings.ToLower(segs[i])
		}
	}
	if len(segs) == 2 {
		u.Owner = segs[0]
	}
	u.Name = segs[len(segs)-1]
	u.Canonical = "https://" + host + "/" + strings.Join(segs, "/")
	return u, nil
}

// DisplayName is "owner/name" from the last two path segments.
func (u RepoURL) DisplayName() string {
	segs := strings.Split(strings.TrimPrefix(u.Canonical, "https://"+u.Host+"/"), "/")
	return strings.Join(segs[len(segs)-2:], "/")
}

func badURL(why string) error { return fail(Invalid, "bad repository URL: %s", why) }
