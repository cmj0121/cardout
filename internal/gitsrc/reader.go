// Package gitsrc reads a remote repository without cloning it: the GitHub REST API for
// github.com, and the git binary against a per-repo bare cache for every other host.
package gitsrc

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// Source is the repository to read.
type Source struct {
	URL    string // canonical https URL
	GitHub bool
	Token  string // "" = anonymous; GitHub only
}

// Commit is one commit on the scanned branch.
type Commit struct {
	SHA      string
	Trailers []string // values of the trailer key, e.g. "CO-3F9A1B2C-42"
	At       time.Time
}

// Cursor marks the newest commit already scanned; the zero value scans the full window.
type Cursor struct {
	SHA string
	At  time.Time
}

// IsZero reports whether the cursor is unset.
func (c Cursor) IsZero() bool { return c.SHA == "" }

// Reasons a repository is unreadable.
const (
	ReasonAuth        = "auth"
	ReasonNotFound    = "not_found"
	ReasonRateLimited = "rate_limited"
	ReasonNetwork     = "network"
	ReasonUnsupported = "unsupported"
	ReasonTooLarge    = "too_large" // a response or file over the read limit
)

// ReadError marks the repository unreadable for Reason. It never carries the token.
type ReadError struct {
	Reason string
	Until  time.Time // a rate limit: when GitHub takes the token again; zero when unknown
	Detail string    // what the operator can change to make it readable; "" when nothing
}

func (e *ReadError) Error() string {
	if e.Detail != "" {
		return "repository unreadable: " + e.Reason + ": " + e.Detail
	}
	return "repository unreadable: " + e.Reason
}

func readErr(reason string) error { return &ReadError{Reason: reason} }

// Reader reads a repository's default branch, files and commit trailers.
type Reader interface {
	// Probe discovers the default branch (GitHub: GET /repos/{o}/{r}; others: git ls-remote --symref <url> HEAD).
	Probe(ctx context.Context, src Source) (defaultBranch string, err error)
	// Head returns the current head SHA of branch (GitHub: GET /repos/{o}/{r}/commits/{branch};
	// others: git ls-remote against the cache's origin remote, no fetch).
	Head(ctx context.Context, src Source, branch string) (sha string, err error)
	// ReadFile returns the bytes of path at branch; (nil, nil) when the file does not exist.
	ReadFile(ctx context.Context, src Source, branch, path string) ([]byte, error)
	// Range returns the commits in base..branch (reachable from branch, not from base), newest first,
	// with values of trailer key. GitHub: GET /repos/{o}/{r}/compare/{base}...{branch}; an unknown base is not_found.
	Range(ctx context.Context, src Source, base, branch, key string) ([]Commit, error)
	// Commits returns the commits on branch after cur, or since `since` when cur is zero, newest first,
	// each with the values of trailer `key`; next is the new cursor.
	Commits(ctx context.Context, src Source, branch, key string, since time.Time, cur Cursor) (cs []Commit, next Cursor, err error)
}

// cursorSlack widens a cursor-bounded scan: commits that land by merge or fast-forward
// carry committer dates older than the moment they reach the branch.
const cursorSlack = 24 * time.Hour

// orDefaultClient returns hc, or a client with a 60 s timeout when hc is nil.
func orDefaultClient(hc *http.Client) *http.Client {
	if hc == nil {
		return &http.Client{Timeout: 60 * time.Second}
	}
	return hc
}

// New returns a Reader that dispatches on src.GitHub. cacheDir holds the git CLI's bare caches,
// swept of what an interrupted cache creation left behind. hc reaches the GitHub API at base
// (nil is a client with a 60 s timeout, "" api.github.com). private lets the git CLI read a
// host on a private network (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7); this machine,
// link-local and metadata addresses are refused either way. logger receives the causes behind
// read errors (debug) and rate-limit backoffs and refused private hosts (warn).
func New(cacheDir string, hc *http.Client, base string, private bool, logger zerolog.Logger, opts ...Option) Reader {
	hc = orDefaultClient(hc)
	if base == "" {
		base = defaultAPI
	}
	sweepInits(cacheDir, logger)
	return &dispatch{gh: newGitHub(hc, base, logger, opts...), git: newGitCLI(cacheDir, private, logger)}
}

// sweepInits removes the <dir>/.init-* directories of interrupted cache creations.
func sweepInits(dir string, logger zerolog.Logger) {
	stale, _ := filepath.Glob(filepath.Join(dir, initPrefix+"*"))
	for _, p := range stale {
		if err := os.RemoveAll(p); err != nil {
			logger.Warn().Err(err).Str("path", p).Msg("stale git cache init directory not removed")
		}
	}
}

type dispatch struct {
	gh  Reader
	git Reader
}

func (d *dispatch) pick(src Source) Reader {
	if src.GitHub {
		return d.gh
	}
	return d.git
}

func (d *dispatch) Probe(ctx context.Context, src Source) (string, error) {
	return d.pick(src).Probe(ctx, src)
}

func (d *dispatch) Head(ctx context.Context, src Source, branch string) (string, error) {
	return d.pick(src).Head(ctx, src, branch)
}

func (d *dispatch) Range(ctx context.Context, src Source, base, branch, key string) ([]Commit, error) {
	return d.pick(src).Range(ctx, src, base, branch, key)
}

func (d *dispatch) ReadFile(ctx context.Context, src Source, branch, path string) ([]byte, error) {
	return d.pick(src).ReadFile(ctx, src, branch, path)
}

func (d *dispatch) Commits(ctx context.Context, src Source, branch, key string, since time.Time, cur Cursor) ([]Commit, Cursor, error) {
	return d.pick(src).Commits(ctx, src, branch, key, since, cur)
}

// scanBound is the oldest committer date a scan has to cover.
func scanBound(since time.Time, cur Cursor) time.Time {
	if cur.IsZero() {
		return since
	}
	return cur.At.Add(-cursorSlack)
}

// afterCursor keeps the commits newer than cur (cs is newest first) and returns the next cursor.
func afterCursor(cs []Commit, cur Cursor) ([]Commit, Cursor) {
	if !cur.IsZero() {
		for i, c := range cs {
			if c.SHA == cur.SHA {
				cs = cs[:i]
				break
			}
		}
	}
	if len(cs) == 0 {
		return nil, cur
	}
	return cs, Cursor{SHA: cs[0].SHA, At: cs[0].At}
}

var (
	trailerKeyPattern = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
	trailerLine       = regexp.MustCompile(`^([A-Za-z0-9-]+)[ \t]*:[ \t]*(.*)$`)
	// branchPattern rejects what git refuses in a branch name plus anything that could read as an option or refspec.
	branchPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	shaPattern    = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
)

func validBranch(b string) bool {
	return branchPattern.MatchString(b) && !strings.HasPrefix(b, "-") && !strings.Contains(b, "..") &&
		!strings.HasSuffix(b, ".lock") && !strings.HasSuffix(b, "/") && !strings.HasPrefix(b, "/")
}

// parseTrailers returns the values of trailer key (case-insensitive) in message's trailer block,
// the last paragraph when every line of it is a trailer or a continuation line, as git interpret-trailers reads it.
func parseTrailers(message, key string) []string {
	paras := paragraphs(message)
	if len(paras) < 2 {
		return nil
	}
	block := paras[len(paras)-1]
	type kv struct{ k, v string }
	var all []kv
	for _, line := range block {
		if line[0] == ' ' || line[0] == '\t' {
			if len(all) == 0 {
				return nil
			}
			all[len(all)-1].v += " " + strings.TrimSpace(line)
			continue
		}
		m := trailerLine.FindStringSubmatch(line)
		if m == nil {
			return nil
		}
		all = append(all, kv{m[1], strings.TrimSpace(m[2])})
	}
	var out []string
	for _, t := range all {
		if strings.EqualFold(t.k, key) {
			out = append(out, t.v)
		}
	}
	return out
}

func paragraphs(message string) [][]string {
	var paras [][]string
	var cur []string
	for line := range strings.SplitSeq(strings.ReplaceAll(message, "\r\n", "\n"), "\n") {
		line = strings.TrimRight(line, " \t")
		if line == "" {
			if cur != nil {
				paras = append(paras, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if cur != nil {
		paras = append(paras, cur)
	}
	return paras
}
