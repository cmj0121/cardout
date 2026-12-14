package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/safego"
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

// MergeStore is what the merge check needs of the store: the readable repositories and their
// rules, the cards that are due, and closing the ones whose work landed.
type MergeStore interface {
	store.Merges
	store.Rules
	credStore
	ListReadable(ctx context.Context) ([]core.Repo, error)
	SetRepoRead(ctx context.Context, hash string, st core.RepoRead) error
	WorkspaceID(ctx context.Context, slug string) (int64, error)
	GetCard(ctx context.Context, key string) (core.Card, error)
	ListCards(ctx context.Context, f core.CardFilter) ([]core.Card, error)
	CloseCard(ctx context.Context, key, text string, by core.Actor) (core.Closed, error)
	CloseLanded(ctx context.Context, key, text string, by core.Actor) (core.Closed, error)
}

// MergeChecker reads repositories through a gitsrc.Reader, syncs their rules and merges the
// passed verifying cards whose trailer has landed on the default branch.
type MergeChecker struct {
	st     MergeStore
	rd     gitsrc.Reader
	pub    *Broker
	logger zerolog.Logger
	now    func() time.Time
	tick   time.Duration

	metrics *metrics   // counts each refresh's result; nil counts nothing
	creds   *repoCreds // picks the token each repository reads with
	pool    *fairPool  // runs the checks, a share per workspace

	loop  context.Context // the merge loop's context; background reads stop with it
	reads chan struct{}   // slots of background reads in flight

	bgMu    sync.Mutex      // orders readLater against drain
	stopped bool            // drain has run: readLater drops new work
	queued  map[string]bool // repository hash -> its read waits for a slot
	bg      sync.WaitGroup  // background reads in flight
}

// maxBackgroundReads bounds the background first reads in flight.
const maxBackgroundReads = 4

// NewMergeChecker returns a checker over st (which should publish its changes) reading through rd.
func NewMergeChecker(st MergeStore, rd gitsrc.Reader, pub *Broker, logger zerolog.Logger) *MergeChecker {
	return &MergeChecker{st: st, rd: rd, pub: pub, logger: logger, now: time.Now, tick: mergeTick,
		creds: &repoCreds{st: st}, pool: newFairPool(DefaultWorkerShare), loop: context.Background(),
		reads: make(chan struct{}, maxBackgroundReads), queued: map[string]bool{}}
}

// readLater runs the first read of repository hash in the background on the merge loop's
// context, at most maxBackgroundReads at a time; the loop's WaitGroup waits for it (drain).
// While a read of hash waits for a slot, asking again queues nothing more.
func (m *MergeChecker) readLater(hash string) {
	m.bgMu.Lock()
	defer m.bgMu.Unlock()
	if m.stopped || m.loop.Err() != nil || m.queued[hash] {
		return
	}
	m.queued[hash] = true
	read := func() {
		select {
		case m.reads <- struct{}{}:
			m.unqueue(hash)
		case <-m.loop.Done():
			m.unqueue(hash)
			return
		}
		defer func() { <-m.reads }()
		ctx, cancel := context.WithTimeout(m.loop, checkTimeout)
		defer cancel()
		if _, _, err := m.refresh(ctx, hash); err != nil && !m.deleted(ctx, hash) {
			m.logger.Error().Err(err).Str("repo", hash).Msg("first read failed")
		}
	}
	m.bg.Go(func() { safego.Do(m.logger, "first read", read) })
}

// unqueue lets readLater queue repository hash again: its read has started or been dropped.
func (m *MergeChecker) unqueue(hash string) {
	m.bgMu.Lock()
	delete(m.queued, hash)
	m.bgMu.Unlock()
}

// rereadLogin reads again, in the background, every repository that borrows the GitHub
// account login's token, so a new sign-in's token takes effect at once.
func (m *MergeChecker) rereadLogin(ctx context.Context, login string) {
	repos, err := m.st.ListReadable(ctx)
	if err != nil {
		reqLog(ctx, &m.logger).Error().Err(err).Str("login", login).Msg("re-read after sign-in: list repositories")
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
		reqLog(ctx, &m.logger).Info().Str("login", login).Int("repos", n).Msg("re-reading repositories with the new sign-in token")
	}
}

// drain stops readLater and trigger taking new work and waits for the background reads and
// checks in flight.
func (m *MergeChecker) drain() {
	m.bgMu.Lock()
	m.stopped = true
	m.bgMu.Unlock()
	m.bg.Wait()
	m.pool.wait()
}

// Run starts, once per tick until ctx is done, a check of every due repository not already
// being checked.
func (m *MergeChecker) Run(ctx context.Context) {
	t := time.NewTicker(m.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			safego.Do(m.logger, "merge check", func() { m.dispatchDue(ctx) })
		}
	}
}

// checkAll runs dispatchDue and waits for every check it started.
func (m *MergeChecker) checkAll(ctx context.Context) {
	m.dispatchDue(ctx)
	m.pool.wait()
}

// trigger starts a check of repository hash of workspace ws now, whatever its merge interval,
// when it has an open card: a push to its default branch may have landed one. A check already
// running is run once more afterwards. It reports whether a check was started or asked for.
func (m *MergeChecker) trigger(ws int64, hash string) bool {
	m.bgMu.Lock()
	defer m.bgMu.Unlock()
	if m.stopped || m.loop.Err() != nil {
		return false
	}
	ctx := store.InWorkspace(m.loop, ws)
	m.pool.run(m.loop, ws, hash, true, func() {
		safego.Do(m.logger, "merge check", func() {
			due, open, err := m.st.MergeDue(ctx, hash)
			if err != nil || len(due) == 0 && len(open) == 0 {
				if err != nil && !m.deleted(ctx, hash) {
					m.logger.Error().Err(err).Str("repo", hash).Msg("merge check: schedule")
				}
				return
			}
			m.check(ctx, hash)
		})
	})
	return true
}

// check runs CheckRepo on hash under checkTimeout, logging a failure.
func (m *MergeChecker) check(ctx context.Context, hash string) {
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	if err := m.CheckRepo(cctx, hash); err != nil && !m.deleted(ctx, hash) {
		reqLog(ctx, &m.logger).Error().Err(err).Str("repo", hash).Msg("merge check failed")
	}
}

// dispatchDue starts, through the pool, CheckRepo on every repository with a URL that has an
// open card, whose last check is at least its rules' merge interval ago and that is not being
// checked already.
func (m *MergeChecker) dispatchDue(ctx context.Context) {
	repos, err := m.st.ListReadable(ctx)
	if err != nil {
		reqLog(ctx, &m.logger).Error().Err(err).Msg("merge check: list repositories")
		return
	}
	for _, repo := range repos {
		if ctx.Err() != nil {
			return
		}
		// listed across workspaces, each repo is then checked within its own
		ws, wctx, err := m.inRepoWorkspace(ctx, repo)
		if err != nil {
			if !m.deleted(ctx, repo.Hash) {
				reqLog(ctx, &m.logger).Error().Err(err).Str("repo", repo.Hash).Msg("merge check: workspace")
			}
			continue
		}
		due, err := m.due(wctx, repo)
		if err != nil {
			if !m.deleted(ctx, repo.Hash) {
				reqLog(ctx, &m.logger).Error().Err(err).Str("repo", repo.Hash).Msg("merge check: schedule")
			}
			continue
		}
		if !due {
			continue
		}
		m.pool.run(ctx, ws, repo.Hash, false, func() {
			safego.Do(m.logger, "merge check", func() { m.check(wctx, repo.Hash) })
		})
	}
}

// inRepoWorkspace returns the id of the workspace owning repo and ctx scoped to it.
func (m *MergeChecker) inRepoWorkspace(ctx context.Context, repo core.Repo) (int64, context.Context, error) {
	id, err := m.st.WorkspaceID(ctx, repo.Workspace)
	if err != nil {
		return 0, nil, err
	}
	return id, store.InWorkspace(ctx, id), nil
}

// deleted reports whether repository hash no longer exists, as when it is deleted while it is
// read: its check then simply ends, with nothing to record and no failure to log.
func (m *MergeChecker) deleted(ctx context.Context, hash string) bool {
	_, err := store.FindRepo(ctx, m.st, hash)
	if core.CodeOf(err) != core.NotFound {
		return false
	}
	reqLog(ctx, &m.logger).Debug().Str("repo", hash).Msg("merge check: repository deleted")
	return true
}

// due reports whether repo has a due passed card or any open card, and its interval has passed.
func (m *MergeChecker) due(ctx context.Context, repo core.Repo) (bool, error) {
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
// It runs while the repository's workspace is read only too, whatever starts it: its schedule, a
// webhook or a person's refresh.
func (m *MergeChecker) refresh(ctx context.Context, hash string) (_ core.Repo, readOK bool, err error) {
	defer func() { m.metrics.mergeCheck(checkResult(readOK, err)) }()
	ctx = store.AllowReadOnly(ctx)
	repo, err := store.FindRepo(ctx, m.st, hash)
	if err != nil {
		return core.Repo{}, false, err
	}
	if repo.URL == nil {
		return core.Repo{}, false, invalid("repository " + hash + " has no URL")
	}
	u, err := core.ParseRepoURL(*repo.URL)
	if err != nil {
		return core.Repo{}, false, err
	}
	src, inst, read, cause := m.read(ctx, hash, u)
	var scanErr error
	if read.Status == core.ReadOK {
		read, cause, scanErr = m.scan(ctx, repo, src, read)
	}
	m.creds.rateLimited(inst, cause)
	if err := m.st.SetRepoRead(ctx, hash, read); err != nil {
		return core.Repo{}, false, err
	}
	m.logRead(hash, repo.ReadStatus, read, cause)
	if scanErr != nil {
		return core.Repo{}, false, scanErr
	}
	repo, err = store.FindRepo(ctx, m.st, hash)
	return repo, read.Status == core.ReadOK, err
}

// logRead logs a change of the repo's read status from prev: Warn when it stops being readable
// or cause is a rate limit, Info when it becomes readable again. cause is the read failure, if any.
func (m *MergeChecker) logRead(hash, prev string, read core.RepoRead, cause error) {
	e, _ := errors.AsType[*gitsrc.ReadError](cause)
	limited := e != nil && e.Reason == gitsrc.ReasonRateLimited
	switch {
	case read.Status == core.ReadUnreadable && (prev == core.ReadOK || limited):
		m.logger.Warn().Str("repo", hash).Str("reason", read.Error).Str("status", read.Status).Str("was", prev).
			Msg("repository unreadable")
	case read.Status == core.ReadOK && prev == core.ReadUnreadable:
		m.logger.Info().Str("repo", hash).Str("status", read.Status).Str("was", prev).Msg("repository readable again")
	}
}

// source returns the gitsrc source of the repository at u with the token it reads with, and the
// GitHub App installation that token is from (0 for none).
func (m *MergeChecker) source(ctx context.Context, hash string, u core.RepoURL) (gitsrc.Source, int64, error) {
	token, inst, err := m.creds.tokenOf(ctx, hash, u)
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		reqLog(ctx, &m.logger).Warn().Str("repo", hash).Str("reason", e.Reason).Msg("repository token unavailable")
		return gitsrc.Source{}, inst, err
	}
	if err != nil {
		reqLog(ctx, &m.logger).Warn().Err(err).Str("repo", hash).Msg("repository token unreadable")
		return gitsrc.Source{}, 0, errors.New("the stored token cannot be decrypted; enter it again")
	}
	return gitsrc.Source{URL: u.Canonical, GitHub: u.GitHub, Token: token}, inst, nil
}

// read probes the repository and syncs its rules; the result is what SetRepoRead records, with
// whether the default branch has .cardout.yaml, and cause the failure behind an unreadable result.
// inst is the GitHub App installation it read through, 0 for none.
func (m *MergeChecker) read(ctx context.Context, hash string, u core.RepoURL) (src gitsrc.Source, inst int64, _ core.RepoRead, _ error) {
	src, inst, err := m.source(ctx, hash, u)
	if err != nil {
		return src, inst, core.RepoRead{Status: core.ReadUnreadable, Error: err.Error()}, err
	}
	branch, err := m.rd.Probe(ctx, src)
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok && e.Reason == gitsrc.ReasonAuth && inst == 0 {
		if token, ok := m.creds.renewLogin(ctx, hash, src.Token); ok {
			src.Token = token
			branch, err = m.rd.Probe(ctx, src)
		}
	}
	if err != nil {
		return src, inst, core.RepoRead{Status: core.ReadUnreadable, Error: err.Error()}, err
	}
	text, err := m.rd.ReadFile(ctx, src, branch, rulesFile)
	if err != nil {
		return src, inst, core.RepoRead{Status: core.ReadUnreadable, Error: err.Error(), DefaultBranch: branch}, err
	}
	file := core.RulesFilePresent
	if text == nil {
		file = core.RulesFileMissing // not a read failure: rules an agent sent stay in force (SyncRules)
	}
	if _, _, err := m.st.SyncRules(ctx, hash, text, core.SourceRemote, core.System); err != nil {
		msg := "rules sync failed"
		if e, ok := errors.AsType[*core.Error](err); ok {
			msg = rulesFile + ": " + e.Message
		} else {
			reqLog(ctx, &m.logger).Error().Err(err).Str("repo", hash).Msg("rules sync failed")
		}
		return src, inst, core.RepoRead{Status: core.ReadUnreadable, Error: msg, DefaultBranch: branch, RulesFile: file}, err
	}
	return src, inst, core.RepoRead{Status: core.ReadOK, DefaultBranch: branch, RulesFile: file}, nil
}

// scanBranch is the branch trailers land on: the rules' git.default_branch when it is set
// (differs from the default), else the discovered default branch.
func scanBranch(rules core.Rules, discovered string) string {
	if rules.DefaultBranch != core.DefaultRules().DefaultBranch || discovered == "" {
		return rules.DefaultBranch
	}
	return discovered
}

// scan merges the repo's due passed cards whose trailer landed and counts a check for the
// others. A card with a verify base counts only trailers in base..branch; one without counts the
// full window (oldest such card's creation minus 24 h). A card whose base is no longer on the
// branch is not landed and its check says so. Any other read failure returns read as unreadable
// and counts nothing, with the failure as cause; a store failure is returned as err.
func (m *MergeChecker) scan(ctx context.Context, repo core.Repo, src gitsrc.Source, read core.RepoRead) (_ core.RepoRead, cause, err error) {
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
		return core.RepoRead{Status: core.ReadUnreadable, Error: err.Error(), DefaultBranch: read.DefaultBranch}, err, nil
	}
	if next.SHA != "" {
		read.CursorSHA, read.CursorAt = next.SHA, &next.At
	}
	res, err := m.st.MergeCheck(ctx, repo.Hash, sc, core.System)
	if err != nil {
		return read, nil, err
	}
	reqLog(ctx, &m.logger).Info().Str("repo", repo.Hash).Strs("merged", res.Merged).Strs("counted", res.Counted).
		Strs("blocked", res.Blocked).Msg("merge check")
	return read, nil, nil
}

// landed returns the merge scan of due on branch and the cursor after the window read, if one was.
// Its errors are read failures.
func (m *MergeChecker) landed(ctx context.Context, src gitsrc.Source, branch, key string,
	due []core.Card) (core.MergeScan, gitsrc.Cursor, error) {
	sc := core.MergeScan{Notes: map[string]string{}}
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
			sc.Landed = append(sc.Landed, core.Landing{Key: c.Key, Base: c.VerifyBase})
		}
	}
	return sc, next, nil
}

// trailerSet returns the trailer values of cs that have the card key form CO-<HASH>-<n>.
func trailerSet(cs []gitsrc.Commit) map[string]bool {
	set := map[string]bool{}
	for _, c := range cs {
		for _, v := range c.Trailers {
			v = strings.ToUpper(strings.TrimSpace(v))
			if _, ok := core.KeyRepo(v); ok {
				set[v] = true
			}
		}
	}
	return set
}

// recordBase stores the default-branch head as the verify base of card, which has just moved
// to verifying: the remote head, else the repo's scan cursor, else none. A card that already has
// a verify base keeps it, so a trailer that landed after its first move to verifying still counts
// once it comes back to verifying (a routine round clears it). It returns the card as stored
// afterwards; a failure is logged and card returned unchanged.
func (m *MergeChecker) recordBase(ctx context.Context, card core.Card) core.Card {
	if card.Status != "verifying" || card.VerifyBase != nil {
		return card
	}
	ctx = store.AllowReadOnly(ctx)
	base, err := m.head(ctx, card.Repo)
	if err == nil {
		err = m.st.SetVerifyBase(ctx, card.Key, base)
	}
	if err == nil {
		card, err = m.st.GetCard(ctx, card.Key)
	}
	if err != nil {
		reqLog(ctx, &m.logger).Error().Err(err).Str("card", card.Key).Msg("verify base not recorded")
	}
	return card
}

// closeCard closes key for by. A task or bug that has not merged, with open cards stacked on it,
// closes through CloseLanded when its trailer is on the default branch, so they go on; otherwise,
// or when the branch cannot be read, through CloseCard, which blocks them.
func (m *MergeChecker) closeCard(ctx context.Context, key, text string, by core.Actor) (core.Closed, error) {
	if m.baseLanded(ctx, key) {
		return m.st.CloseLanded(ctx, key, text, by)
	}
	return m.st.CloseCard(ctx, key, text, by)
}

// baseLanded reports whether key is a task or bug, neither merged nor closed, that has open cards
// stacked on it and whose trailer the default branch carries, scanning the window from its
// creation whatever its verify base. A failed read reports false.
func (m *MergeChecker) baseLanded(ctx context.Context, key string) bool {
	c, err := m.st.GetCard(ctx, key)
	if err != nil || (c.Type != "task" && c.Type != "bug") || (!slices.Contains(core.OpenStatuses, c.Status) && c.Status != "blocked") {
		return false
	}
	cards, err := m.st.ListCards(ctx, core.CardFilter{Repo: c.Repo, Status: core.OpenStatuses})
	if err != nil || !slices.ContainsFunc(cards, func(d core.Card) bool { return d.StackedOn != nil && *d.StackedOn == key }) {
		return false
	}
	ctx = store.AllowReadOnly(ctx)
	repo, err := store.FindRepo(ctx, m.st, c.Repo)
	if err != nil || repo.URL == nil {
		return false
	}
	u, err := core.ParseRepoURL(*repo.URL)
	if err != nil {
		return false
	}
	src, inst, err := m.source(ctx, c.Repo, u)
	if err != nil {
		return false
	}
	rules, err := m.st.GetRules(ctx, c.Repo)
	if err != nil {
		return false
	}
	rctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	c.VerifyBase = nil
	sc, _, err := m.landed(rctx, src, scanBranch(rules, deref(repo.DefaultBranch)), rules.Trailer, []core.Card{c})
	m.creds.rateLimited(inst, err)
	if err != nil {
		reqLog(ctx, &m.logger).Warn().Err(err).Str("card", key).Msg("closed base's landing unreadable; blocking the cards stacked on it")
		return false
	}
	return len(sc.Landed) > 0
}

// head returns the default-branch head of repo for a verify base; nil when unknown.
func (m *MergeChecker) head(ctx context.Context, hash string) (*string, error) {
	repo, err := store.FindRepo(ctx, m.st, hash)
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
	u, err := core.ParseRepoURL(*repo.URL)
	if err != nil {
		return nil, err
	}
	src, inst, err := m.source(ctx, hash, u)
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
	m.creds.rateLimited(inst, err)
	if err != nil {
		reqLog(ctx, &m.logger).Warn().Err(err).Str("repo", hash).Msg("default-branch head unreadable; using the scan cursor")
		return fallback()
	}
	return &sha, nil
}

// probe checks that the repository at u is readable with token before anything is stored.
// A missing, private or unsupported repository is Invalid; a network failure, rate limit or
// timeout is an unavailableError.
func (m *MergeChecker) probe(ctx context.Context, u core.RepoURL, token string) error {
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
