// Package issuesync creates the GitHub issue of each card waiting for one, as the repository's
// github.issue_sync rule asks, and writes what happens on a card to the issue it is linked to: its
// comments, and its end as merged or closed.
package issuesync

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/fairpool"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/safego"
	"github.com/cmj0121/cardout/internal/store"
)

// tick is how often the issue sync looks for due cards when no card change wakes it.
var tick = time.Minute

// timeout caps one GitHub request of the issue sync; a drain does not cut it short.
var timeout = 10 * time.Second

// batch is how many cards one IssueSyncDue read returns.
const batch = 50

// Store is what the issue sync needs of the store: its state, each card and its repository.
type Store interface {
	store.IssueSync
	store.RepoLister
	GetCard(ctx context.Context, key string) (core.Card, error)
}

// Syncer writes cards to GitHub issues, one way. It creates the issue of each card waiting for one,
// ending its body in the card's marker: a create whose answer was lost is looked up by that marker
// before it is tried again. It then writes what happens on a card to the issue it is linked to: each
// new comment or reply becomes an issue comment, merged closes the issue as completed and closed as not
// planned. The activity log is its outbox: a card's sync cursor moves past each event once
// GitHub has it, so a restart carries on where it stopped and nothing is written twice.
type Syncer struct {
	st     Store
	gh     gitsrc.GitHubAPI
	creds  *repocreds.Picker // picks the token each repository writes with
	pool   *fairpool.Pool    // syncs the repositories, a share per workspace
	makers *fairpool.Pool    // creates the repositories' issues, a share of its own
	wake   <-chan struct{}
	logger zerolog.Logger
	now    func() time.Time
	tick   time.Duration

	creates chan struct{} // asks for another creation pass; one signal waiting stands for all
	obs     Observer

	mu         sync.Mutex
	lastCreate map[string]time.Time       // repository hash -> when its last create ended
	spent      map[credential][]time.Time // when each credential's creates of the last hour began
	warned     map[stopCause]time.Time    // when a stopped repository was last logged as a warning
}

// The results of an issue create, as Observer.Create receives them.
const (
	ResultCreated = "created" // GitHub made the issue
	ResultFound   = "found"   // an earlier create had made it
	ResultFailed  = "failed"  // the failure is on the card, which is tried again later
	ResultHeld    = "held"    // a rate limit or the create budget put a repository's creates off
)

// Observer hears of the creation passes, for the metrics; a nil field hears nothing.
type Observer struct {
	Create  func(result string)
	Waiting func(cards int) // once a pass: the cards waiting for their issue
}

// Option adjusts a Syncer.
type Option func(*Syncer)

// WithObserver makes o hear of the creation passes.
func WithObserver(o Observer) Option { return func(s *Syncer) { s.obs = o } }

// New returns a sync over st (which should publish its changes) writing through gh with the
// token creds picks, share repositories of one workspace at a time (fairpool.DefaultShare
// below 1) for the creates and as many for the rest, woken by every signal on wake: a card changed.
func New(st Store, gh gitsrc.GitHubAPI, creds *repocreds.Picker, share int, wake <-chan struct{}, logger zerolog.Logger, opts ...Option) *Syncer {
	s := &Syncer{st: st, gh: gh, creds: creds, pool: fairpool.New(share), makers: fairpool.New(share),
		wake: wake, logger: logger, now: time.Now, tick: tick, creates: make(chan struct{}, 1),
		lastCreate: map[string]time.Time{}, spent: map[credential][]time.Time{}, warned: map[stopCause]time.Time{}}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Run creates the due issues and syncs the due cards, each in a loop of its own so that neither
// waits for the other: at start, after every card change and once per tick, until ctx is done and
// both loops have ended.
func (s *Syncer) Run(ctx context.Context) {
	t := time.NewTicker(s.tick)
	defer t.Stop()
	// one signal waiting for a busy loop stands for all that come meanwhile: its next turn reads
	// every due card
	syncs := make(chan struct{}, 1)
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() {
		defer s.makers.Wait() // no pass waits for the creates it starts
		s.loop(ctx, "issue create", s.creates, s.createAll)
	})
	wg.Go(func() { s.loop(ctx, "issue sync", syncs, s.syncAll) })
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
		signal(s.creates)
		signal(syncs)
	}
}

// signal asks for another turn of the loop reading c, unless one is asked for already.
func signal(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// loop runs turn at once and after every signal on wake, until ctx is done.
func (s *Syncer) loop(ctx context.Context, name string, wake <-chan struct{}, turn func(context.Context)) {
	for {
		safego.Do(s.logger, name, func() { turn(ctx) })
		select {
		case <-ctx.Done():
			return
		case <-wake:
		}
	}
}

// syncAll syncs every due card, a batch at a time: within a batch each repository's cards in
// order, the repositories through the pool, so one workspace's slow ones hold only its share.
func (s *Syncer) syncAll(ctx context.Context) {
	for ctx.Err() == nil {
		due, err := s.st.IssueSyncDue(ctx, batch)
		if err != nil {
			if ctx.Err() == nil {
				s.logger.Error().Err(err).Msg("issue sync: list due cards")
			}
			return
		}
		var repos []string
		byRepo := map[string][]core.IssueSync{}
		for _, d := range due {
			if byRepo[d.Repo] == nil {
				repos = append(repos, d.Repo)
			}
			byRepo[d.Repo] = append(byRepo[d.Repo], d)
		}
		for _, hash := range repos {
			cards := byRepo[hash]
			s.inRepo(ctx, "issue sync", s.pool, cards[0].Workspace, hash, false, func(ctx context.Context) { s.syncRepo(ctx, hash, cards) })
		}
		s.pool.Wait()
		if len(due) < batch {
			return
		}
	}
}

// inRepo runs fn, a job of the loop name, for repository hash of workspace ws through pool, once more
// with rerun when the repository was still busy. The due cards are listed across workspaces, and fn's
// ctx is within the repository's own; a read-only workspace still mirrors its merge check's events.
func (s *Syncer) inRepo(ctx context.Context, name string, pool *fairpool.Pool, ws int64, hash string, rerun bool, fn func(context.Context)) {
	wctx := store.AllowReadOnly(store.InWorkspace(ctx, ws))
	pool.Run(ctx, ws, hash, rerun, func() {
		safego.Do(s.logger, name, func() { fn(wctx) })
	})
}

// syncRepo syncs cards, all of repository hash, in order.
func (s *Syncer) syncRepo(ctx context.Context, hash string, cards []core.IssueSync) {
	t := s.target(ctx, hash)
	for _, d := range cards {
		if ctx.Err() != nil {
			return
		}
		s.syncCard(ctx, t, d)
	}
}

// issueTarget is the GitHub repository a card's issue lives in and the token that writes to it;
// err says why there is none.
type issueTarget struct {
	fullName, token string
	installation    int64 // the GitHub App installation token is from; 0 for none
	err             error
}

// target returns where the issues of repository hash are written: the token of the GitHub App
// installation covering it, the repo's own token, or the one it borrows from a member's sign-in.
func (s *Syncer) target(ctx context.Context, hash string) issueTarget {
	repo, err := store.FindRepo(ctx, s.st, hash)
	if err != nil {
		return issueTarget{err: err}
	}
	var u core.RepoURL
	if repo.URL != nil {
		u, err = core.ParseRepoURL(*repo.URL)
	}
	if repo.URL == nil || err != nil || !u.GitHub || u.Owner == "" {
		return issueTarget{err: errors.New("the repository is not on github.com")}
	}
	token, inst, err := s.creds.TokenOf(ctx, hash, u)
	if _, ok := errors.AsType[*gitsrc.ReadError](err); ok || core.CodeOf(err) == core.NotApproved {
		return issueTarget{err: err}
	}
	if err != nil {
		return issueTarget{err: errors.New("the stored token cannot be decrypted; enter it again")}
	}
	if token == "" {
		return issueTarget{err: errors.New("the repository has no GitHub token: add one under Source, or sign in with GitHub to lend it yours")}
	}
	return issueTarget{fullName: u.Owner + "/" + u.Name, token: token, installation: inst}
}

// syncCard writes d's events to its issue in order, moving the cursor past each one GitHub
// took; the first failure stops the card until its next attempt is due.
func (s *Syncer) syncCard(ctx context.Context, t issueTarget, d core.IssueSync) {
	if core.CodeOf(t.err) == core.NotApproved {
		return // closed since the card was listed: IssueSyncDue lists it again once approved
	}
	if t.err != nil {
		s.failed(ctx, d, t.err)
		return
	}
	var done, recorded int64
	for _, e := range d.Events {
		if ctx.Err() != nil {
			break
		}
		wrote, err := s.apply(ctx, t, d, e)
		if err != nil {
			if done > recorded && !s.synced(ctx, d.Key, done) {
				return
			}
			if done > 0 {
				d.Attempts = 0 // progress made: the failures in a row start again
			}
			s.creds.RateLimited(t.installation, err)
			s.failed(ctx, d, err)
			return
		}
		done = e.Seq
		if wrote {
			if !s.synced(ctx, d.Key, done) {
				return
			}
			recorded = done
		}
	}
	if done > recorded {
		s.synced(ctx, d.Key, done)
	}
}

// apply writes event e of d to its issue; wrote is false for an event the sync leaves out.
func (s *Syncer) apply(ctx context.Context, t issueTarget, d core.IssueSync, e core.SyncEvent) (wrote bool, err error) {
	switch {
	case e.Kind == "comment" || e.Kind == "reply":
		body := fmt.Sprintf("Comment by %s on card `%s`:\n\n%s", actorName(e.Actor), d.Key, inert(e.Text))
		return true, s.call(ctx, func(c context.Context) error {
			return s.gh.CommentIssue(c, t.token, t.fullName, d.Issue.Number, body)
		})
	case e.To == "merged":
		return true, s.close(ctx, t, d, gitsrc.CloseCompleted, "")
	case e.To == "closed":
		why := fmt.Sprintf("Card `%s` was closed as not planned by %s:\n\n%s", d.Key, actorName(e.Actor), inert(e.Text))
		return true, s.close(ctx, t, d, gitsrc.CloseNotPlanned, why)
	}
	return false, nil
}

// close closes d's issue with reason, first commenting why when it is set; an issue already
// closed is left alone.
func (s *Syncer) close(ctx context.Context, t issueTarget, d core.IssueSync, reason, why string) error {
	var open bool
	if err := s.call(ctx, func(c context.Context) (err error) {
		open, err = s.gh.IssueOpen(c, t.token, t.fullName, d.Issue.Number)
		return err
	}); err != nil || !open {
		return err
	}
	if why != "" {
		if err := s.call(ctx, func(c context.Context) error {
			return s.gh.CommentIssue(c, t.token, t.fullName, d.Issue.Number, why)
		}); err != nil {
			return err
		}
	}
	return s.call(ctx, func(c context.Context) error {
		return s.gh.CloseIssue(c, t.token, t.fullName, d.Issue.Number, reason)
	})
}

// call runs one GitHub request under timeout; a drain does not cancel it, so a write
// GitHub has taken is not left unrecorded.
func (s *Syncer) call(ctx context.Context, fn func(context.Context) error) error {
	return callWithin(context.WithoutCancel(ctx), timeout, fn)
}

// errTimeout is a request to GitHub that ran out of time.
var errTimeout = errors.New("GitHub did not answer in time")

// callWithin runs fn, a request to GitHub, until limit or the end of ctx.
func callWithin(ctx context.Context, limit time.Duration, fn func(context.Context) error) error {
	c, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err := fn(c)
	if err != nil && errors.Is(c.Err(), context.DeadlineExceeded) {
		return errTimeout
	}
	return err
}

// synced records d's cursor at seq; it reports false when that failed.
func (s *Syncer) synced(ctx context.Context, key string, seq int64) bool {
	if _, err := s.st.IssueSynced(context.WithoutCancel(ctx), key, seq); err != nil {
		s.logger.Error().Err(err).Str("card", key).Msg("issue sync: cursor not recorded")
		return false
	}
	return true
}

// failed records the failed attempt of d and when the next one is due.
func (s *Syncer) failed(ctx context.Context, d core.IssueSync, cause error) {
	msg := syncMessage(cause)
	wait := syncBackoff(d.Attempts + 1)
	ev := s.logger.Debug()
	if d.Attempts == 0 {
		ev = s.logger.Warn()
	}
	ev.Str("card", d.Key).Int("issue", d.Issue.Number).Int("attempts", d.Attempts+1).Str("reason", msg).
		Dur("retry_in", wait).Msg("issue sync failed")
	if err := s.st.IssueSyncFailed(context.WithoutCancel(ctx), d.Key, msg, s.now().Add(wait)); err != nil {
		s.logger.Error().Err(err).Str("card", d.Key).Msg("issue sync: failure not recorded")
	}
}

// syncBackoff is the wait before attempt n (from 1): a minute, doubling, at most an hour.
func syncBackoff(n int) time.Duration {
	if n > 7 {
		return time.Hour
	}
	return min(time.Minute<<max(n-1, 0), time.Hour)
}

// syncMessage says in plain words why a sync failed, for the board; it never holds a token.
func syncMessage(err error) string {
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		switch e.Reason {
		case gitsrc.ReasonAuth:
			return "GitHub refused the repository's token: replace it under Source, or sign in with GitHub again"
		case gitsrc.ReasonNotFound:
			return "GitHub cannot find the issue, or the repository's token cannot reach it"
		case gitsrc.ReasonRateLimited:
			return "GitHub rate limit reached"
		case gitsrc.ReasonUnsupported:
			return "GitHub refused the request"
		}
		return "GitHub is unavailable"
	}
	if err == nil || errors.Is(err, context.Canceled) {
		return "sync interrupted"
	}
	return err.Error()
}

// actorName names who wrote an event as a code span and, for an agent, the word agent.
func actorName(a core.Actor) string {
	if a.Kind == "agent" {
		return "agent " + codeSpan(a.Name)
	}
	return codeSpan(a.Name)
}

// codeSpan wraps s in a Markdown code span whose fence is longer than any run of backticks in
// s, padded with a space when s starts or ends with one, so s cannot close it early.
func codeSpan(s string) string {
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		s = " " + s + " "
	}
	return fence + s + fence
}

// zwj is the zero-width joiner inert puts between a mention or reference sign and its name.
const zwj = "\u200d"

// mentionOrRef is an @login mention, or a #123 or GH-123 issue reference, as GitHub links them.
var mentionOrRef = regexp.MustCompile(`(@)([A-Za-z0-9])|(#)([0-9])|(?i:(\bGH-)([0-9]))`)

// inert keeps card text that goes to GitHub from notifying anyone or linking an issue under
// the App's or the token's name: a zero-width joiner after each @ and # (and GH-) breaks the
// mention or reference while it still reads the same.
func inert(text string) string {
	return mentionOrRef.ReplaceAllString(text, "${1}${3}${5}"+zwj+"${2}${4}${6}")
}
