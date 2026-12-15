// Parsing a repository URL into its canonical form.

package core

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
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
// paths with fewer than two segments, and loopback, link-local or unspecified hosts (private LAN
// hosts stay allowed). IPv6 literals are not accepted. All of these fail with Invalid.
// Canonical form: "https://" + lower(host) + "/" + path without .git or a trailing "/"; when host == "github.com" the path is lowercased too.
func ParseRepoURL(raw string) (RepoURL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return RepoURL{}, Errorf(Invalid, "repository URL is required")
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
	if localHost(host) {
		return RepoURL{}, badURL("loopback, link-local and metadata hosts are not allowed")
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

// localHost reports a host that names this machine or its cloud metadata service: localhost,
// *.localhost, metadata.google.internal, and IPv4 literals (in any form curl accepts) that are
// loopback, link-local or in 0.0.0.0/8. IPv6 literals never get here: hostPattern rejects them.
// It looks nothing up, so a name that resolves to such an address passes; the git reader
// (gitsrc) resolves the host and refuses those addresses before it connects.
func localHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "metadata.google.internal" {
		return true
	}
	ip, ok := looseIPv4(host)
	return ok && (ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.As4()[0] == 0)
}

// looseIPv4 parses the inet_aton forms (1 to 4 parts, each decimal, 0-prefixed octal or 0x hex)
// that curl resolves as an IPv4 address, e.g. "127.1" or "2130706433".
func looseIPv4(host string) (netip.Addr, bool) {
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return netip.Addr{}, false
	}
	nums := make([]uint64, len(parts))
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 0, 32)
		if err != nil || strings.HasPrefix(p, "0o") || strings.HasPrefix(p, "0b") || strings.Contains(p, "_") {
			return netip.Addr{}, false
		}
		nums[i] = n
	}
	last := len(nums) - 1
	for _, n := range nums[:last] {
		if n > 0xff {
			return netip.Addr{}, false
		}
	}
	if nums[last] >= 1<<(8*(4-last)) {
		return netip.Addr{}, false
	}
	v := nums[last]
	for i, n := range nums[:last] {
		v |= n << (8 * (3 - i))
	}
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}), true
}

func badURL(why string) error { return Errorf(Invalid, "bad repository URL: %s", why) }
