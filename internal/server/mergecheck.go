package server

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

// rulesFile is the repository file the server reads its rules from.
const rulesFile = ".cardout.yaml"

// checkTimeout caps one synchronous remote read (import, PATCH, refresh, repo_sync, one scheduled check).
var checkTimeout = 60 * time.Second

// headTimeout caps the default-branch head read when a card enters verifying.
var headTimeout = 10 * time.Second

// mergeTick is how often Run looks for repositories due a merge check.
var mergeTick = time.Minute

// MergeChecker reads repositories through a gitsrc.Reader, syncs their rules and merges the
// passed verifying cards whose trailer has landed on the default branch.
type MergeChecker struct {
	st     store.Store
	rd     gitsrc.Reader
	pub    *Broker
	logger zerolog.Logger
	now    func() time.Time
	tick   time.Duration

	metrics *metrics   // counts each refresh's result; nil counts nothing
	creds   *repoCreds // picks the token each repository reads with

	loop  context.Context // the merge loop's context; background reads stop with it
	reads chan struct{}   // slots of background reads in flight

	bgMu    sync.Mutex     // orders readLater against drain
	stopped bool           // drain has run: readLater drops new work
	bg      sync.WaitGroup // background reads in flight
}

// maxBackgroundReads bounds the background first reads in flight.
const maxBackgroundReads = 4

// NewMergeChecker returns a checker over st (which should publish its changes) reading through rd.
func NewMergeChecker(st store.Store, rd gitsrc.Reader, pub *Broker, logger zerolog.Logger) *MergeChecker {
	return &MergeChecker{st: st, rd: rd, pub: pub, logger: logger, now: time.Now, tick: mergeTick,
		creds: &repoCreds{st: st}, loop: context.Background(), reads: make(chan struct{}, maxBackgroundReads)}
}

// readLater runs the first read of repository hash in the background on the merge loop's
// context, at most maxBackgroundReads at a time; the loop's WaitGroup waits for it (drain).
func (m *MergeChecker) readLater(hash string) {
	m.bgMu.Lock()
	defer m.bgMu.Unlock()
	if m.stopped || m.loop.Err() != nil {
		return
	}
	read := func() {
		select {
		case m.reads <- struct{}{}:
		case <-m.loop.Done():
			return
		}
		defer func() { <-m.reads }()
		ctx, cancel := context.WithTimeout(m.loop, checkTimeout)
		defer cancel()
		if _, _, err := m.refresh(ctx, hash); err != nil && !m.deleted(ctx, hash) {
			m.logger.Error().Err(err).Str("repo", hash).Msg("first read failed")
		}
	}
	m.bg.Go(read)
}

// rereadLogin reads again, in the background, every repository that borrows the GitHub
// account login's token, so a new sign-in's token takes effect at once.
func (m *MergeChecker) rereadLogin(ctx context.Context, login string) {
	repos, err := m.st.ListReadable(ctx)
	if err != nil {
		m.logger.Error().Err(err).Str("login", login).Msg("re-read after sign-in: list repositories")
		return
	}
	n := 0
	for _, r := range repos {
		if r.TokenLogin == login {
			m.readLater(r.Hash)
			n++
		}
	}
	if n > 0 {
		m.logger.Info().Str("login", login).Int("repos", n).Msg("re-reading repositories with the new sign-in token")
	}
}

// drain stops readLater taking new work and waits for the background reads in flight.
func (m *MergeChecker) drain() {
	m.bgMu.Lock()
	m.stopped = true
	m.bgMu.Unlock()
	m.bg.Wait()
}

// Run checks every due repository once per tick until ctx is done.
func (m *MergeChecker) Run(ctx context.Context) {
	t := time.NewTicker(m.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.checkAll(ctx)
		}
	}
}

// checkAll runs CheckRepo on every repository with a URL that has an open card and whose last
// check is at least its rules' merge interval ago.
func (m *MergeChecker) checkAll(ctx context.Context) {
	repos, err := m.st.ListReadable(ctx)
	if err != nil {
		m.logger.Error().Err(err).Msg("merge check: list repositories")
		return
	}
	for _, repo := range repos {
		if ctx.Err() != nil {
			return
		}
		// listed across workspaces, each repo is then checked within its own
		wctx, err := m.inRepoWorkspace(ctx, repo)
		if err != nil {
			if !m.deleted(ctx, repo.Hash) {
				m.logger.Error().Err(err).Str("repo", repo.Hash).Msg("merge check: workspace")
			}
			continue
		}
		due, err := m.due(wctx, repo)
		if err != nil {
			if !m.deleted(ctx, repo.Hash) {
				m.logger.Error().Err(err).Str("repo", repo.Hash).Msg("merge check: schedule")
			}
			continue
		}
		if !due {
			continue
		}
		cctx, cancel := context.WithTimeout(wctx, checkTimeout)
		err = m.CheckRepo(cctx, repo.Hash)
		cancel()
		if err != nil && !m.deleted(ctx, repo.Hash) {
			m.logger.Error().Err(err).Str("repo", repo.Hash).Msg("merge check failed")
		}
	}
}

// inRepoWorkspace scopes ctx to the workspace owning repo.
func (m *MergeChecker) inRepoWorkspace(ctx context.Context, repo store.Repo) (context.Context, error) {
	id, err := m.st.WorkspaceID(ctx, repo.Workspace)
	if err != nil {
		return nil, err
	}
	return store.InWorkspace(ctx, id), nil
}

// deleted reports whether repository hash no longer exists, as when it is deleted while it is
// read: its check then simply ends, with nothing to record and no failure to log.
func (m *MergeChecker) deleted(ctx context.Context, hash string) bool {
	_, err := findRepo(ctx, m.st, hash)
	if store.CodeOf(err) != store.NotFound {
		return false
	}
	m.logger.Debug().Str("repo", hash).Msg("merge check: repository deleted")
	return true
}

// due reports whether repo has a due passed card or any open card, and its interval has passed.
func (m *MergeChecker) due(ctx context.Context, repo store.Repo) (bool, error) {
	due, open, err := m.st.MergeDue(ctx, repo.Hash)
	if err != nil || len(due) == 0 && len(open) == 0 {
		return false, err
	}
	if repo.CheckAt == nil {
		return true, nil
	}
	rules, err := m.st.GetRules(ctx, repo.Hash)
	if err != nil {
		return false, err
	}
	return !m.now().Before(repo.CheckAt.Add(time.Duration(rules.MergeInterval) * time.Minute)), nil
}

// CheckRepo reads the repository's default branch and .cardout.yaml, syncs its rules, merges
// the due passed cards whose trailer landed and records the read status. A read failure is
// recorded, not returned.
func (m *MergeChecker) CheckRepo(ctx context.Context, hash string) error {
	_, _, err := m.refresh(ctx, hash)
	return err
}

// refresh does CheckRepo and returns the repo as stored afterwards and whether the read succeeded.
func (m *MergeChecker) refresh(ctx context.Context, hash string) (_ store.Repo, readOK bool, err error) {
	defer func() { m.metrics.mergeCheck(checkResult(readOK, err)) }()
	repo, err := findRepo(ctx, m.st, hash)
	if err != nil {
		return store.Repo{}, false, err
	}
	if repo.URL == nil {
		return store.Repo{}, false, invalid("repository " + hash + " has no URL")
	}
	u, err := store.ParseRepoURL(*repo.URL)
	if err != nil {
		return store.Repo{}, false, err
	}
	src, read, cause := m.read(ctx, hash, u)
	var scanErr error
	if read.Status == store.ReadOK {
		read, cause, scanErr = m.scan(ctx, repo, src, read)
	}
	if err := m.st.SetRepoRead(ctx, hash, read); err != nil {
		return store.Repo{}, false, err
	}
	m.logRead(hash, repo.ReadStatus, read, cause)
	if scanErr != nil {
		return store.Repo{}, false, scanErr
	}
	repo, err = findRepo(ctx, m.st, hash)
	return repo, read.Status == store.ReadOK, err
}

// logRead logs a change of the repo's read status from prev: Warn when it stops being readable
// or cause is a rate limit, Info when it becomes readable again. cause is the read failure, if any.
func (m *MergeChecker) logRead(hash, prev string, read store.RepoRead, cause error) {
	e, _ := errors.AsType[*gitsrc.ReadError](cause)
	limited := e != nil && e.Reason == gitsrc.ReasonRateLimited
	switch {
	case read.Status == store.ReadUnreadable && (prev == store.ReadOK || limited):
		m.logger.Warn().Str("repo", hash).Str("reason", read.Error).Str("status", read.Status).Str("was", prev).
			Msg("repository unreadable")
	case read.Status == store.ReadOK && prev == store.ReadUnreadable:
		m.logger.Info().Str("repo", hash).Str("status", read.Status).Str("was", prev).Msg("repository readable again")
	}
}

// source returns the gitsrc source of the repository at u with the token it reads with.
func (m *MergeChecker) source(ctx context.Context, hash string, u store.RepoURL) (gitsrc.Source, error) {
	token, err := m.creds.token(ctx, hash, u)
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		m.logger.Warn().Str("repo", hash).Str("reason", e.Reason).Msg("github app installation token unavailable")
		return gitsrc.Source{}, err
	}
	if err != nil {
		m.logger.Warn().Err(err).Str("repo", hash).Msg("repository token unreadable")
		return gitsrc.Source{}, errors.New("the stored token cannot be decrypted; enter it again")
	}
	return gitsrc.Source{URL: u.Canonical, GitHub: u.GitHub, Token: token}, nil
}

// read probes the repository and syncs its rules; the result is what SetRepoRead records, with
// whether the default branch has .cardout.yaml, and cause the failure behind an unreadable result.
func (m *MergeChecker) read(ctx context.Context, hash string, u store.RepoURL) (gitsrc.Source, store.RepoRead, error) {
	src, err := m.source(ctx, hash, u)
	if err != nil {
		return src, store.RepoRead{Status: store.ReadUnreadable, Error: err.Error()}, err
	}
	branch, err := m.rd.Probe(ctx, src)
	if err != nil {
		return src, store.RepoRead{Status: store.ReadUnreadable, Error: err.Error()}, err
	}
	text, err := m.rd.ReadFile(ctx, src, branch, rulesFile)
	if err != nil {
		return src, store.RepoRead{Status: store.ReadUnreadable, Error: err.Error(), DefaultBranch: branch}, err
	}
	file := store.RulesFilePresent
	if text == nil {
		file = store.RulesFileMissing // not a read failure: rules an agent sent stay in force (SyncRules)
	}
	if _, _, err := m.st.SyncRules(ctx, hash, text, store.SourceRemote, store.System); err != nil {
		msg := "rules sync failed"
		if e, ok := errors.AsType[*store.Error](err); ok {
			msg = rulesFile + ": " + e.Message
		} else {
			m.logger.Error().Err(err).Str("repo", hash).Msg("rules sync failed")
		}
		return src, store.RepoRead{Status: store.ReadUnreadable, Error: msg, DefaultBranch: branch, RulesFile: file}, err
	}
	return src, store.RepoRead{Status: store.ReadOK, DefaultBranch: branch, RulesFile: file}, nil
}

// scanBranch is the branch trailers land on: the rules' git.default_branch when it is set
// (differs from the default), else the discovered default branch.
func scanBranch(rules store.Rules, discovered string) string {
	if rules.DefaultBranch != store.DefaultRules().DefaultBranch || discovered == "" {
		return rules.DefaultBranch
	}
	return discovered
}

// scan merges the repo's due passed cards whose trailer landed and counts a check for the
// others. A card with a verify base counts only trailers in base..branch; one without counts the
// full window (oldest such card's creation minus 24 h). A card whose base is no longer on the
// branch is not landed and its check says so. Any other read failure returns read as unreadable
// and counts nothing, with the failure as cause; a store failure is returned as err.
func (m *MergeChecker) scan(ctx context.Context, repo store.Repo, src gitsrc.Source, read store.RepoRead) (_ store.RepoRead, cause, err error) {
	due, _, err := m.st.MergeDue(ctx, repo.Hash)
	if err != nil || len(due) == 0 {
		return read, nil, err
	}
	rules, err := m.st.GetRules(ctx, repo.Hash)
	if err != nil {
		return read, nil, err
	}
	branch := scanBranch(rules, read.DefaultBranch)
	sc, next, err := m.landed(ctx, src, branch, rules.Trailer, due)
	if err != nil {
		return store.RepoRead{Status: store.ReadUnreadable, Error: err.Error(), DefaultBranch: read.DefaultBranch}, err, nil
	}
	if next.SHA != "" {
		read.CursorSHA, read.CursorAt = next.SHA, &next.At
	}
	res, err := m.st.MergeCheck(ctx, repo.Hash, sc, store.System)
	if err != nil {
		return read, nil, err
	}
	m.logger.Info().Str("repo", repo.Hash).Strs("merged", res.Merged).Strs("counted", res.Counted).
		Strs("blocked", res.Blocked).Msg("merge check")
	return read, nil, nil
}

// landed returns the merge scan of due on branch and the cursor after the window read, if one was.
// Its errors are read failures.
func (m *MergeChecker) landed(ctx context.Context, src gitsrc.Source, branch, key string,
	due []store.Card) (store.MergeScan, gitsrc.Cursor, error) {
	sc := store.MergeScan{Notes: map[string]string{}}
	var next gitsrc.Cursor
	var since time.Time
	for _, c := range due {
		sc.Checked = append(sc.Checked, c.Key)
		if c.VerifyBase != nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, c.CreatedAt)
		if err != nil {
			return sc, next, fmt.Errorf("card %s created at %q: %w", c.Key, c.CreatedAt, err)
		}
		if since.IsZero() || at.Before(since) {
			since = at
		}
	}
	var window map[string]bool // trailer values in the full window
	if !since.IsZero() {
		cs, n, err := m.rd.Commits(ctx, src, branch, key, since.Add(-24*time.Hour), gitsrc.Cursor{})
		if err != nil {
			return sc, next, err
		}
		window, next = trailerSet(cs), n
	}
	ranges := map[string]map[string]bool{} // verify base -> trailer values in base..branch; nil = base gone
	for _, c := range due {
		set := window
		if c.VerifyBase != nil {
			base := *c.VerifyBase
			if _, ok := ranges[base]; !ok {
				cs, err := m.rd.Range(ctx, src, base, branch, key)
				if e, nf := errors.AsType[*gitsrc.ReadError](err); nf && e.Reason == gitsrc.ReasonNotFound {
					ranges[base] = nil
				} else if err != nil {
					return sc, next, err
				} else {
					ranges[base] = trailerSet(cs)
				}
			}
			if set = ranges[base]; set == nil {
				sc.Notes[c.Key] = fmt.Sprintf("verify base %s is no longer on %s", base[:min(len(base), 7)], branch)
			}
		}
		if set[c.Key] {
			sc.Landed = append(sc.Landed, store.Landing{Key: c.Key, Base: c.VerifyBase})
		}
	}
	return sc, next, nil
}

// trailerSet returns the trailer values of cs that have the card key form CO-<HASH>-<n>.
func trailerSet(cs []gitsrc.Commit) map[string]bool {
	set := map[string]bool{}
	for _, c := range cs {
		for _, v := range c.Trailers {
			if v = strings.ToUpper(strings.TrimSpace(v)); cardKey.MatchString(v) {
				set[v] = true
			}
		}
	}
	return set
}

var cardKey = regexp.MustCompile(`^CO-[0-9A-F]{8}-[1-9][0-9]*$`)

// recordBase stores the default-branch head as the verify base of card, which has just moved
// to verifying: the remote head, else the repo's scan cursor, else none. It returns the card
// as stored afterwards; a failure is logged and card returned unchanged.
func (m *MergeChecker) recordBase(ctx context.Context, card store.Card) store.Card {
	if card.Status != "verifying" {
		return card
	}
	base, err := m.head(ctx, card.Repo)
	if err == nil {
		err = m.st.SetVerifyBase(ctx, card.Key, base)
	}
	if err == nil {
		card, err = m.st.GetCard(ctx, card.Key)
	}
	if err != nil {
		m.logger.Error().Err(err).Str("card", card.Key).Msg("verify base not recorded")
	}
	return card
}

// head returns the default-branch head of repo for a verify base; nil when unknown.
func (m *MergeChecker) head(ctx context.Context, hash string) (*string, error) {
	repo, err := findRepo(ctx, m.st, hash)
	if err != nil {
		return nil, err
	}
	fallback := func() (*string, error) {
		if repo.CursorSHA == "" {
			return nil, nil
		}
		return &repo.CursorSHA, nil
	}
	if repo.URL == nil {
		return fallback()
	}
	u, err := store.ParseRepoURL(*repo.URL)
	if err != nil {
		return nil, err
	}
	src, err := m.source(ctx, hash, u)
	if err != nil {
		return fallback()
	}
	rules, err := m.st.GetRules(ctx, hash)
	if err != nil {
		return nil, err
	}
	discovered := deref(repo.DefaultBranch)
	hctx, cancel := context.WithTimeout(ctx, headTimeout)
	defer cancel()
	sha, err := m.rd.Head(hctx, src, scanBranch(rules, discovered))
	if err != nil {
		m.logger.Warn().Err(err).Str("repo", hash).Msg("default-branch head unreadable; using the scan cursor")
		return fallback()
	}
	return &sha, nil
}

// probe checks that the repository at u is readable with token before anything is stored.
// A missing, private or unsupported repository is Invalid; a network failure, rate limit or
// timeout is an unavailableError.
func (m *MergeChecker) probe(ctx context.Context, u store.RepoURL, token string) error {
	_, err := m.rd.Probe(ctx, gitsrc.Source{URL: u.Canonical, GitHub: u.GitHub, Token: token})
	if err == nil {
		return nil
	}
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		switch e.Reason {
		case gitsrc.ReasonNetwork, gitsrc.ReasonRateLimited:
			return &unavailableError{"unreadable: " + e.Reason}
		}
		return invalid("unreadable: " + e.Reason)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &unavailableError{"unreadable: timed out"}
	}
	return err
}

// unavailableError is a remote read that failed for a reason that may pass (502 unavailable).
type unavailableError struct{ msg string }

func (e *unavailableError) Error() string { return e.msg }

// offline is the Reader of a server built without WithReader: every read is unsupported.
type offline struct{}

func (offline) err() error { return &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported} }

func (o offline) Probe(context.Context, gitsrc.Source) (string, error) { return "", o.err() }
func (o offline) Head(context.Context, gitsrc.Source, string) (string, error) {
	return "", o.err()
}
func (o offline) ReadFile(context.Context, gitsrc.Source, string, string) ([]byte, error) {
	return nil, o.err()
}
func (o offline) Range(context.Context, gitsrc.Source, string, string, string) ([]gitsrc.Commit, error) {
	return nil, o.err()
}
func (o offline) Commits(context.Context, gitsrc.Source, string, string, time.Time, gitsrc.Cursor) ([]gitsrc.Commit, gitsrc.Cursor, error) {
	return nil, gitsrc.Cursor{}, o.err()
}
