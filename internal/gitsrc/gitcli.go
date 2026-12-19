// The reader of non-GitHub hosts: the git binary against a bare cache per repository.

package gitsrc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

const (
	gitTimeout     = 60 * time.Second
	fallbackDepth  = "--depth=200"
	remoteName     = "origin"
	maxStderrBytes = 64 << 10
	// maxStdoutBytes bounds what one git command may print (a log of the scan window, a file).
	maxStdoutBytes = 8 << 20
	// maxFileBytes bounds a file ReadFile returns; it matches core.MaxRulesText.
	maxFileBytes = 64 << 10
	// waitDelay is how long a timed-out git's output pipes may stay open after it is killed.
	waitDelay = 5 * time.Second
	// initPrefix names the temporary directory a new bare cache is initialised in.
	initPrefix = ".init-"
	// homeDir names the empty directory git runs with as HOME, so no ~/.netrc of the server's user applies.
	homeDir = ".home"
	// noLazyFetch stops a partial clone from fetching missing objects one by one; set on
	// commands that only walk commits.
	noLazyFetch = "GIT_NO_LAZY_FETCH=1"
)

// gitCLI reads non-GitHub hosts with the git binary into a bare cache per repository.
// It never sends credentials and only speaks the protocols in protocols (https in
// production; tests add "file" to read a local bare repository offline).
type gitCLI struct {
	dir       string
	bin       string
	protocols []string
	// private lets a repository URL resolve to a private-network address.
	private bool
	logger  zerolog.Logger
	// resolve looks a host's addresses up before git reaches it (the system resolver; tests stub it).
	resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	// Range fetches deepenStep commits, then deepens by deepenStep up to deepenTries times to reach base.
	deepenStep  int
	deepenTries int

	mu    sync.Mutex
	locks map[string]*sync.Mutex // bare cache path -> serialises git calls on it
}

// newGitCLI keeps its caches in cacheDir, made absolute here: git runs inside it, so a relative
// path would name another directory from there.
func newGitCLI(cacheDir string, private bool, logger zerolog.Logger) *gitCLI {
	if abs, err := filepath.Abs(cacheDir); err == nil {
		cacheDir = abs
	}
	return &gitCLI{
		dir: cacheDir, bin: "git", protocols: []string{"https"}, private: private, logger: logger,
		resolve: systemResolve, deepenStep: 200, deepenTries: 3,
		locks: map[string]*sync.Mutex{},
	}
}

func (g *gitCLI) Probe(ctx context.Context, src Source) (string, error) {
	ctx, err := g.check(ctx, src.URL)
	if err != nil {
		return "", err
	}
	out, _, err := g.run(ctx, "", "ls-remote", "--symref", "--", src.URL, "HEAD")
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		ref, head, ok := strings.Cut(line, "\t")
		if ok && head == "HEAD" && strings.HasPrefix(ref, "ref: refs/heads/") {
			return strings.TrimPrefix(ref, "ref: refs/heads/"), nil
		}
	}
	return "", readErr(ReasonUnsupported)
}

func (g *gitCLI) Head(ctx context.Context, src Source, branch string) (string, error) {
	ctx, err := g.check(ctx, src.URL)
	if err != nil {
		return "", err
	}
	if !validBranch(branch) {
		return "", readErr(ReasonUnsupported)
	}
	repo, unlock, err := g.open(ctx, src.URL)
	if err != nil {
		return "", err
	}
	defer unlock()
	ref := "refs/heads/" + branch
	out, _, err := g.run(ctx, repo, "ls-remote", "--", remoteName, ref)
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if sha, name, ok := strings.Cut(line, "\t"); ok && name == ref {
			return sha, nil
		}
	}
	return "", readErr(ReasonNotFound)
}

func (g *gitCLI) ReadFile(ctx context.Context, src Source, branch, path string) ([]byte, error) {
	ctx, err := g.check(ctx, src.URL)
	if err != nil {
		return nil, err
	}
	if !validBranch(branch) {
		return nil, readErr(ReasonUnsupported)
	}
	repo, unlock, err := g.open(ctx, src.URL)
	if err != nil {
		return nil, err
	}
	defer unlock()
	ref := "refs/heads/" + branch
	if _, err := g.fetch(ctx, repo, ref, "--filter=blob:none", "--depth=1"); err != nil {
		return nil, err
	}
	obj := ref + ":" + strings.TrimLeft(path, "/")
	size, stderr, err := g.run(ctx, repo, "cat-file", "-s", obj)
	if err != nil {
		if missingPath(stderr) {
			return nil, nil
		}
		return nil, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(size)))
	if err != nil {
		return nil, readErr(ReasonUnsupported)
	}
	if n > maxFileBytes {
		g.logger.Debug().Str("path", path).Int("size", n).Int("limit", maxFileBytes).Msg("git file too large")
		return nil, readErr(ReasonTooLarge)
	}
	out, _, err := g.run(ctx, repo, "show", obj)
	return out, err
}

func (g *gitCLI) Commits(ctx context.Context, src Source, branch, key string, since time.Time, cur Cursor) ([]Commit, Cursor, error) {
	ctx, err := g.check(ctx, src.URL)
	if err != nil {
		return nil, cur, err
	}
	if !validBranch(branch) || !trailerKeyPattern.MatchString(key) {
		return nil, cur, readErr(ReasonUnsupported)
	}
	repo, unlock, err := g.open(ctx, src.URL)
	if err != nil {
		return nil, cur, err
	}
	defer unlock()

	ref := "refs/heads/" + branch
	bound := scanBound(since, cur)
	window := []string{"--filter=tree:0"}
	if !bound.IsZero() {
		window = append(window, "--shallow-since="+bound.UTC().Format(time.RFC3339))
	}
	empty, err := g.fetch(ctx, repo, ref, window...)
	if err != nil {
		return nil, cur, err
	}
	if empty {
		return nil, cur, nil
	}

	var revs []string
	if !bound.IsZero() {
		revs = append(revs, "--since="+bound.UTC().Format(time.RFC3339))
	}
	cs, err := g.log(ctx, repo, key, append(revs, ref)...)
	if err != nil {
		return nil, cur, err
	}
	cs, next := afterCursor(cs, cur)
	return cs, next, nil
}

func (g *gitCLI) Range(ctx context.Context, src Source, base, branch, key string) ([]Commit, error) {
	ctx, err := g.check(ctx, src.URL)
	if err != nil {
		return nil, err
	}
	if !validBranch(branch) || !trailerKeyPattern.MatchString(key) || !shaPattern.MatchString(base) {
		return nil, readErr(ReasonUnsupported)
	}
	repo, unlock, err := g.open(ctx, src.URL)
	if err != nil {
		return nil, err
	}
	defer unlock()

	ref := "refs/heads/" + branch
	step := strconv.Itoa(g.deepenStep)
	if _, err := g.fetch(ctx, repo, ref, "--filter=tree:0", "--depth="+step); err != nil {
		return nil, err
	}
	for try := 0; ; try++ {
		// base is usable once it is an ancestor of the branch inside the fetched history; one
		// that is present but not an ancestor (a rewritten branch) is usable once the history
		// cannot grow further.
		if _, _, err := g.runEnv(ctx, repo, noLazyFetch, "merge-base", "--is-ancestor", base, ref); err == nil {
			break
		}
		if _, err := os.Stat(filepath.Join(repo, "shallow")); err != nil || try == g.deepenTries {
			if _, _, err := g.runEnv(ctx, repo, noLazyFetch, "cat-file", "-e", base+"^{commit}"); err != nil {
				return nil, readErr(ReasonNotFound)
			}
			break
		}
		if _, err := g.fetch(ctx, repo, ref, "--filter=tree:0", "--deepen="+step); err != nil {
			return nil, err
		}
	}
	return g.log(ctx, repo, key, base+".."+ref)
}

// log lists the commits of revs newest first with the values of trailer key.
func (g *gitCLI) log(ctx context.Context, repo, key string, revs ...string) ([]Commit, error) {
	args := []string{"log", "--format=%H%x00%cI%x00%(trailers:key=" + key + ",valueonly)%x1e"}
	out, _, err := g.runEnv(ctx, repo, noLazyFetch, append(append(args, revs...), "--")...)
	if err != nil {
		return nil, err
	}
	var cs []Commit
	for rec := range strings.SplitSeq(string(out), "\x1e") {
		f := strings.SplitN(strings.TrimLeft(rec, "\n"), "\x00", 3)
		if len(f) != 3 {
			continue
		}
		at, err := time.Parse(time.RFC3339, f[1])
		if err != nil {
			return nil, readErr(ReasonUnsupported)
		}
		var trailers []string
		for v := range strings.SplitSeq(f[2], "\n") {
			if v = strings.TrimSpace(v); v != "" {
				trailers = append(trailers, v)
			}
		}
		cs = append(cs, Commit{SHA: f[0], Trailers: trailers, At: at})
	}
	return cs, nil
}

// fetch updates ref in repo from its remote with the window options. When the host refuses
// --filter it retries without --filter and --shallow-since, keeping the caller's --depth or
// --deepen (--depth=200 when it gave neither). empty is true when the window selects no
// commits (--shallow-since newer than the branch tip).
func (g *gitCLI) fetch(ctx context.Context, repo, ref string, opts ...string) (empty bool, err error) {
	fetch := func(opts []string) (string, error) {
		args := append([]string{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head"}, opts...)
		_, stderr, err := g.run(ctx, repo, append(args, "--", remoteName, "+"+ref+":"+ref)...)
		return strings.ToLower(stderr), err
	}
	stderr, err := fetch(opts)
	switch {
	case err == nil:
		return false, nil
	case strings.Contains(stderr, "filter"):
		_, err = fetch(withoutFilter(opts))
		return false, err
	case strings.Contains(stderr, "shallow") && strings.Contains(stderr, "error processing"),
		strings.Contains(stderr, "no commits selected"):
		return true, nil
	}
	return false, err
}

func withoutFilter(opts []string) []string {
	var out []string
	bounded := false
	for _, o := range opts {
		switch {
		case strings.HasPrefix(o, "--filter="), strings.HasPrefix(o, "--shallow-since="):
		case strings.HasPrefix(o, "--depth="), strings.HasPrefix(o, "--deepen="):
			bounded = true
			out = append(out, o)
		default:
			out = append(out, o)
		}
	}
	if !bounded {
		out = append(out, fallbackDepth)
	}
	return out
}

// open returns the bare cache of url and locks it. A new cache is initialised (remote
// origin = url) in a temporary directory and renamed into place, so a cache that exists is
// always complete.
func (g *gitCLI) open(ctx context.Context, rawURL string) (string, func(), error) {
	sum := sha256.Sum256([]byte(rawURL))
	repo := filepath.Join(g.dir, hex.EncodeToString(sum[:])[:16]+".git")

	g.mu.Lock()
	l, ok := g.locks[repo]
	if !ok {
		l = &sync.Mutex{}
		g.locks[repo] = l
	}
	g.mu.Unlock()
	l.Lock()

	if _, err := os.Stat(repo); err != nil {
		if err := g.create(ctx, repo, rawURL); err != nil {
			l.Unlock()
			return "", nil, err
		}
	}
	return repo, l.Unlock, nil
}

func (g *gitCLI) create(ctx context.Context, repo, rawURL string) error {
	if err := os.MkdirAll(g.dir, 0o700); err != nil {
		return readErr(ReasonUnsupported)
	}
	tmp, err := os.MkdirTemp(g.dir, initPrefix)
	if err != nil {
		return readErr(ReasonUnsupported)
	}
	// After the rename tmp is gone; on failure a leftover is swept by the next New.
	defer func() { _ = os.RemoveAll(tmp) }()
	if _, _, err := g.run(ctx, "", "init", "--quiet", "--bare", "--", tmp); err != nil {
		return err
	}
	if _, _, err := g.run(ctx, tmp, "config", "remote."+remoteName+".url", rawURL); err != nil {
		return err
	}
	if err := os.Rename(tmp, repo); err != nil {
		return readErr(ReasonUnsupported)
	}
	return nil
}

// systemResolve looks host's addresses up with the system resolver.
func systemResolve(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// pinKey keys, in a read's context, the http.curloptResolve entry ("host:port:addr,...") that
// pins the URL's host to the addresses check accepted.
type pinKey struct{}

// metadataAddrs are the cloud instance metadata services' addresses outside the link-local
// ranges (AWS's IPv6 one); 169.254.169.254 is link-local already.
var metadataAddrs = []netip.Addr{netip.MustParseAddr("fd00:ec2::254")}

// forbiddenAddr reports an address git must not reach for a repository URL: this machine
// (loopback, unspecified, 0.0.0.0/8), link-local (the cloud metadata service at
// 169.254.169.254 among them) or a metadata address, whatever the reader allows; an IPv6
// address carrying an IPv4 (embeddedV4) is that IPv4.
func forbiddenAddr(a netip.Addr) bool {
	a = a.Unmap()
	if slices.ContainsFunc(embeddedV4(a), forbiddenAddr) {
		return true
	}
	return a.IsLoopback() || a.IsUnspecified() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || (a.Is4() && a.As4()[0] == 0) || slices.Contains(metadataAddrs, a)
}

// PrivateRefused is what a read refused for a private address says, in its error and in the log.
const PrivateRefused = "private address; set CARDOUT_GIT_PRIVATE=1 to read repositories on a private network"

// privateRanges are, beside RFC 1918 and fc00::/7, the ranges that are not the public internet:
// a network's own or reserved for a special purpose.
var privateRanges = prefixes(
	"100.64.0.0/10",   // carrier-grade NAT (RFC 6598)
	"192.0.0.0/24",    // IETF protocol assignments (RFC 6890)
	"192.0.2.0/24",    // documentation (RFC 5737)
	"198.18.0.0/15",   // benchmarking (RFC 2544)
	"198.51.100.0/24", // documentation (RFC 5737)
	"203.0.113.0/24",  // documentation (RFC 5737)
	"240.0.0.0/4",     // reserved (RFC 1112) and the limited broadcast address
	"fec0::/10",       // deprecated site-local (RFC 3879), still routed inside a site
	"2001::/32",       // Teredo (RFC 4380): the IPv4 it carries is obfuscated, so the whole range
	"2001:db8::/32",   // documentation (RFC 3849)
)

func prefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(cidrs))
	for i, c := range cidrs {
		out[i] = netip.MustParsePrefix(c)
	}
	return out
}

// embeddedV4Start maps the IPv6 ranges that carry an IPv4 address a translator or tunnel
// forwards to, to the byte that IPv4 starts at: NAT64 (RFC 6052) and its local-use prefix
// (RFC 8215), IPv4-compatible (::a.b.c.d) and IPv4-translated (::ffff:0:a.b.c.d, RFC 2765) in
// the last four bytes, 6to4 (RFC 3056) in bytes 2 to 5.
var embeddedV4Start = map[netip.Prefix]int{
	netip.MustParsePrefix("64:ff9b::/96"):    12,
	netip.MustParsePrefix("64:ff9b:1::/48"):  12,
	netip.MustParsePrefix("::/96"):           12,
	netip.MustParsePrefix("::ffff:0:0:0/96"): 12,
	netip.MustParsePrefix("2002::/16"):       2,
}

// isatapIDs are the ISATAP interface identifiers' first four bytes (RFC 5214): under any
// prefix, 0:5efe or 200:5efe followed by the IPv4 address the tunnel ends at.
var isatapIDs = [][4]byte{{0x00, 0x00, 0x5e, 0xfe}, {0x02, 0x00, 0x5e, 0xfe}}

// embeddedV4 returns the IPv4 addresses an IPv6 address carries, by its range or as an ISATAP
// interface identifier, so the address is judged as each of them would be.
func embeddedV4(a netip.Addr) []netip.Addr {
	if !a.Is6() {
		return nil
	}
	b := a.As16()
	var out []netip.Addr
	for p, at := range embeddedV4Start {
		if p.Contains(a) {
			out = append(out, netip.AddrFrom4([4]byte(b[at:at+4])))
		}
	}
	if slices.Contains(isatapIDs, [4]byte(b[8:12])) {
		out = append(out, netip.AddrFrom4([4]byte(b[12:16])))
	}
	return out
}

// privateAddr reports an address that is not on the public internet: RFC 1918, fc00::/7 or one
// of privateRanges, or an IPv6 address carrying such an IPv4.
func privateAddr(a netip.Addr) bool {
	a = a.Unmap()
	if slices.ContainsFunc(embeddedV4(a), privateAddr) {
		return true
	}
	return a.IsPrivate() || slices.ContainsFunc(privateRanges, func(p netip.Prefix) bool { return p.Contains(a) })
}

// check is checkURL, then resolves the URL's host and refuses it (unsupported) when any of its
// addresses is forbiddenAddr or, unless the reader allows them, privateAddr, or (network) when
// it does not resolve: core.ParseRepoURL stays
// offline and only rejects literal local hosts, so a name such as 127.0.0.1.nip.io is caught
// here. The returned context pins the host to the checked addresses for every git it runs.
//
// git resolves the host again itself, so between this check and its connection a rebinding DNS
// answer could point it elsewhere. The pin (http.curloptResolve, git 2.37 and later; an older git
// ignores the key) closes that gap for git's own lookups; an HTTPS proxy from the environment
// still resolves the host on its side.
func (g *gitCLI) check(ctx context.Context, raw string) (context.Context, error) {
	if err := g.checkURL(raw); err != nil {
		return ctx, err
	}
	u, _ := url.Parse(raw)
	host := u.Hostname()
	if host == "" {
		return ctx, nil // file://, offered only to tests
	}
	addrs, err := g.resolve(ctx, host)
	if err != nil || len(addrs) == 0 {
		g.logger.Debug().Err(err).Str("host", host).Msg("git host does not resolve")
		return ctx, readErr(ReasonNetwork)
	}
	pinned := make([]string, len(addrs))
	for i, a := range addrs {
		if forbiddenAddr(a) {
			g.logger.Debug().Str("host", host).Str("addr", a.String()).Msg("git host resolves to a local address")
			return ctx, readErr(ReasonUnsupported)
		}
		if !g.private && privateAddr(a) {
			g.logger.Warn().Str("host", host).Str("addr", a.String()).Msg("git host refused: " + PrivateRefused)
			return ctx, &ReadError{Reason: ReasonUnsupported, Detail: PrivateRefused}
		}
		pinned[i] = a.Unmap().String()
		if a.Unmap().Is6() {
			pinned[i] = "[" + pinned[i] + "]"
		}
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return ctx, nil // a literal address: nothing to pin
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[u.Scheme]
	}
	if port == "" {
		return ctx, nil
	}
	return context.WithValue(ctx, pinKey{}, host+":"+port+":"+strings.Join(pinned, ",")), nil
}

// checkURL accepts only an absolute URL whose scheme is an allowed protocol, without userinfo.
func (g *gitCLI) checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.HasPrefix(raw, "-") {
		return readErr(ReasonUnsupported)
	}
	if !slices.Contains(g.protocols, u.Scheme) {
		return readErr(ReasonUnsupported)
	}
	return nil
}
