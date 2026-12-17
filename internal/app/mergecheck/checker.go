// Package mergecheck reads the repositories a board is kept for: it syncs their rules and marks
// the passed cards merged once their trailer has landed on the default branch.
package mergecheck

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/fairpool"
	"github.com/cmj0121/cardout/internal/app/logctx"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/safego"
	"github.com/cmj0121/cardout/internal/store"
)

// Timeout caps one remote read: a scheduled check, and what the API waits for when it reads a
// repository for a person or an agent (import, PATCH, refresh, repo_sync).
const Timeout = 60 * time.Second

// mergeTick is how often Run looks for repositories due a merge check.
const mergeTick = time.Minute

// Store is what the merge check needs of the store: the readable repositories and their
// rules, the cards that are due, and closing the ones whose work landed.
type Store interface {
	store.Merges
	store.Rules
	store.RepoLister
	ListReadable(ctx context.Context) ([]core.Repo, error)
	SetRepoRead(ctx context.Context, hash string, st core.RepoRead) error
	WorkspaceID(ctx context.Context, slug string) (int64, error)
	CheckGitHost(ctx context.Context, workspace, host string) error
	GetCard(ctx context.Context, key string) (core.Card, error)
	ListCards(ctx context.Context, f core.CardFilter) ([]core.Card, error)
	CloseCard(ctx context.Context, key, text string, by core.Actor) (core.Closed, error)
	CloseLanded(ctx context.Context, key, text string, by core.Actor) (core.Closed, error)
}

// Checker reads repositories through a gitsrc.Reader, syncs their rules and merges the
// passed verifying cards whose trailer has landed on the default branch.
type Checker struct {
	st     Store
	rd     gitsrc.Reader
	logger zerolog.Logger
	log    logctx.Func // picks the logger of the request a read runs for
	now    func() time.Time
	tick   time.Duration

	count func(result string) // counts each read's result; nil counts nothing
	creds *repocreds.Picker   // picks the token each repository reads with
	pool  *fairpool.Pool      // runs the checks, a share per workspace

	loop  context.Context // the merge loop's context; background reads stop with it
	reads chan struct{}   // slots of background reads in flight

	bgMu    sync.Mutex      // orders ReadLater against Drain
	stopped bool            // Drain has run: ReadLater drops new work
	queued  map[string]bool // repository hash -> its read waits for a slot
	bg      sync.WaitGroup  // background reads in flight
}

// Option configures New.
type Option func(*Checker)

// WithShare sets how many checks one workspace runs at a time; below 1 keeps fairpool.DefaultShare.
func WithShare(n int) Option {
	return func(m *Checker) { m.pool = fairpool.New(n) }
}

// WithLoop sets the context the background reads and the triggered checks run on and stop
// with: the one Run is given. Without it they run until Drain.
func WithLoop(ctx context.Context) Option {
	return func(m *Checker) { m.loop = ctx }
}

// WithCounter makes the checker report each read's result (ResultOK, ResultUnreadable or
// ResultError) to count, as the metrics want it.
func WithCounter(count func(result string)) Option {
	return func(m *Checker) { m.count = count }
}

// WithRequestLog makes what a read logs for a request carry that request's logger.
func WithRequestLog(log logctx.Func) Option {
	return func(m *Checker) { m.log = log }
}

// New returns a checker over st (which should publish its changes) reading through rd with the
// token creds picks.
func New(st Store, rd gitsrc.Reader, creds *repocreds.Picker, logger zerolog.Logger, opts ...Option) *Checker {
	m := &Checker{st: st, rd: rd, logger: logger, now: time.Now, tick: mergeTick,
		creds: creds, pool: fairpool.New(0), loop: context.Background(),
		reads: make(chan struct{}, MaxBackgroundReads), queued: map[string]bool{}}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// Run starts, once per tick until ctx is done, a check of every due repository not already
// being checked.
func (m *Checker) Run(ctx context.Context) {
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

// Trigger starts a check of repository hash of workspace ws now, whatever its merge interval,
// when it has an open card: a push to its default branch may have landed one. A check already
// running is run once more afterwards. It reports whether a check was started or asked for.
func (m *Checker) Trigger(ws int64, hash string) bool {
	m.bgMu.Lock()
	defer m.bgMu.Unlock()
	if m.stopped || m.loop.Err() != nil {
		return false
	}
	ctx := store.InWorkspace(m.loop, ws)
	m.pool.Run(m.loop, ws, hash, true, func() {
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

// check runs CheckRepo on hash under Timeout, logging a failure unless the read is moot.
func (m *Checker) check(ctx context.Context, hash string) {
	cctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	if err := m.CheckRepo(cctx, hash); err != nil && !moot(err) && !m.deleted(ctx, hash) {
		m.log.Of(ctx, &m.logger).Error().Err(err).Str("repo", hash).Msg("merge check failed")
	}
}

// dispatchDue starts, through the pool, CheckRepo on every repository with a URL that has an
// open card, whose last check is at least its rules' merge interval ago and that is not being
// checked already.
func (m *Checker) dispatchDue(ctx context.Context) {
	repos, err := m.st.ListReadable(ctx)
	if err != nil {
		m.log.Of(ctx, &m.logger).Error().Err(err).Msg("merge check: list repositories")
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
				m.log.Of(ctx, &m.logger).Error().Err(err).Str("repo", repo.Hash).Msg("merge check: workspace")
			}
			continue
		}
		due, err := m.due(wctx, repo)
		if err != nil {
			if !m.deleted(ctx, repo.Hash) {
				m.log.Of(ctx, &m.logger).Error().Err(err).Str("repo", repo.Hash).Msg("merge check: schedule")
			}
			continue
		}
		if !due {
			continue
		}
		m.pool.Run(ctx, ws, repo.Hash, false, func() {
			safego.Do(m.logger, "merge check", func() { m.check(wctx, repo.Hash) })
		})
	}
}

// inRepoWorkspace returns the id of the workspace owning repo and ctx scoped to it.
func (m *Checker) inRepoWorkspace(ctx context.Context, repo core.Repo) (int64, context.Context, error) {
	id, err := m.st.WorkspaceID(ctx, repo.Workspace)
	if err != nil {
		return 0, nil, err
	}
	return id, store.InWorkspace(ctx, id), nil
}

// deleted reports whether repository hash no longer exists, as when it is deleted while it is
// read: its check then simply ends, with nothing to record and no failure to log.
func (m *Checker) deleted(ctx context.Context, hash string) bool {
	_, err := store.FindRepo(ctx, m.st, hash)
	if core.CodeOf(err) != core.NotFound {
		return false
	}
	m.log.Of(ctx, &m.logger).Debug().Str("repo", hash).Msg("merge check: repository deleted")
	return true
}

// due reports whether repo has a due passed card or any open card, and its interval has passed.
func (m *Checker) due(ctx context.Context, repo core.Repo) (bool, error) {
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

// Wait returns once every check started so far has ended.
func (m *Checker) Wait() { m.pool.Wait() }
