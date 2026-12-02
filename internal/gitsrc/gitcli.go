package gitsrc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	// maxFileBytes bounds a file ReadFile returns; it matches store.MaxRulesText.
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
	logger    zerolog.Logger
	// Range fetches deepenStep commits, then deepens by deepenStep up to deepenTries times to reach base.
	deepenStep  int
	deepenTries int

	mu    sync.Mutex
	locks map[string]*sync.Mutex // bare cache path -> serialises git calls on it
}

// newGitCLI keeps its caches in cacheDir, made absolute here: git runs inside it, so a relative
// path would name another directory from there.
func newGitCLI(cacheDir string, logger zerolog.Logger) *gitCLI {
	if abs, err := filepath.Abs(cacheDir); err == nil {
		cacheDir = abs
	}
	return &gitCLI{
		dir: cacheDir, bin: "git", protocols: []string{"https"}, logger: logger,
		deepenStep: 200, deepenTries: 3,
		locks: map[string]*sync.Mutex{},
	}
}

func (g *gitCLI) Probe(ctx context.Context, src Source) (string, error) {
	if err := g.checkURL(src.URL); err != nil {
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
	if err := g.checkURL(src.URL); err != nil {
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
	if err := g.checkURL(src.URL); err != nil {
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
	if err := g.checkURL(src.URL); err != nil {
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
	if err := g.checkURL(src.URL); err != nil {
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

// run executes git with the hardening flags in repo (or the cache dir when repo is ""). git runs
// in the cache dir with an empty HOME and looks for no repository above it, so neither the
// server's working directory nor a checkout around the cache lends it config.
// err is always a *ReadError; stderr is returned for callers that tell failures apart.
func (g *gitCLI) run(ctx context.Context, repo string, args ...string) (stdout []byte, stderr string, err error) {
	return g.runEnv(ctx, repo, "", args...)
}

// runEnv is run with one extra environment variable ("" for none).
func (g *gitCLI) runEnv(ctx context.Context, repo, extraEnv string, args ...string) (stdout []byte, stderr string, err error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()

	if err := os.MkdirAll(filepath.Join(g.dir, homeDir), 0o700); err != nil {
		g.logger.Debug().Err(err).Str("dir", g.dir).Msg("git cache directory unusable")
		return nil, "", readErr(ReasonUnsupported)
	}

	full := []string{"-c", "credential.helper=", "-c", "core.askPass=true", "-c", "http.followRedirects=false",
		"-c", "protocol.allow=never"}
	for _, p := range g.protocols {
		full = append(full, "-c", "protocol."+p+".allow=always")
	}
	if repo != "" {
		full = append(full, "--git-dir="+repo)
	}
	cmd := exec.CommandContext(ctx, g.bin, append(full, args...)...)
	cmd.Dir = g.dir
	cmd.Env = append(gitEnv(), "HOME="+filepath.Join(g.dir, homeDir), "GIT_CEILING_DIRECTORIES="+filepath.Dir(g.dir))
	if extraEnv != "" {
		cmd.Env = append(cmd.Env, extraEnv)
	}
	cmd.WaitDelay = waitDelay
	killGroup(cmd)
	var out, errOut bytes.Buffer
	capped := &cappedBuffer{buf: &out, max: maxStdoutBytes}
	cmd.Stdout = capped
	cmd.Stderr = &limitedBuffer{buf: &errOut, max: maxStderrBytes}
	err = cmd.Run()
	switch {
	case capped.over:
		g.logger.Debug().Str("git", args[0]).Int("limit", maxStdoutBytes).Msg("git output too large")
		return nil, "", readErr(ReasonTooLarge)
	case err == nil:
		return out.Bytes(), errOut.String(), nil
	case ctx.Err() != nil:
		g.logger.Debug().Str("git", args[0]).Err(ctx.Err()).Str("stderr", trimStderr(errOut.String())).Msg("git timed out")
		return nil, "", readErr(ReasonNetwork)
	}
	if _, ok := errors.AsType[*exec.ExitError](err); !ok {
		g.logger.Debug().Str("git", args[0]).Err(err).Msg("git did not run")
		return nil, "", readErr(ReasonUnsupported)
	}
	reason := classify(errOut.String())
	g.logger.Debug().Str("git", args[0]).Str("reason", reason).Str("stderr", trimStderr(errOut.String())).Msg("git failed")
	return nil, errOut.String(), readErr(reason)
}

var userinfo = regexp.MustCompile(`://[^/@\s]*@`)

// trimStderr is git's stderr for a debug log: at most 512 bytes, URL userinfo removed.
func trimStderr(s string) string {
	s = strings.TrimSpace(userinfo.ReplaceAllString(s, "://"))
	if len(s) > 512 {
		s = s[:512] + "..."
	}
	return s
}

// gitEnv is the parent environment without GIT_* variables (a hook's GIT_DIR must not leak in),
// locale (stderr is matched in English) or CARDOUT_SECRET, plus no terminal prompt, no askpass helper, and no
// system or global config.
func gitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") && !strings.HasPrefix(kv, "LANG") && !strings.HasPrefix(kv, "LC_") &&
			!strings.HasPrefix(kv, "CARDOUT_SECRET=") {
			env = append(env, kv)
		}
	}
	return append(env,
		"LC_ALL=C",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=true",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
	)
}

func classify(stderr string) string {
	s := strings.ToLower(stderr)
	switch {
	case strings.Contains(s, "authentication failed"), strings.Contains(s, "could not read username"),
		strings.Contains(s, "could not read password"), strings.Contains(s, "terminal prompts disabled"),
		strings.Contains(s, "permission denied"), strings.Contains(s, "returned error: 401"), strings.Contains(s, "returned error: 403"):
		return ReasonAuth
	case strings.Contains(s, "not found"), strings.Contains(s, "does not exist"),
		strings.Contains(s, "does not appear to be a git repository"), strings.Contains(s, "couldn't find remote ref"),
		strings.Contains(s, "returned error: 404"):
		return ReasonNotFound
	case strings.Contains(s, "transport") && strings.Contains(s, "not allowed"),
		strings.Contains(s, "unsupported"), strings.Contains(s, "not supported"):
		return ReasonUnsupported
	case strings.Contains(s, "returned error: 429"), strings.Contains(s, "rate limit"):
		return ReasonRateLimited
	}
	return ReasonNetwork
}

// missingPath reports a cat-file failure for a path absent from the tree.
func missingPath(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "does not exist") || strings.Contains(s, "not a valid object name") ||
		strings.Contains(s, "exists on disk, but not in")
}

// cappedBuffer keeps up to max bytes and then fails every write, which stops git with a broken pipe.
type cappedBuffer struct {
	buf  *bytes.Buffer
	max  int
	over bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > c.max {
		c.over = true
		return 0, errTooLarge
	}
	return c.buf.Write(p)
}

var errTooLarge = errors.New("git output over the limit")

type limitedBuffer struct {
	buf *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
