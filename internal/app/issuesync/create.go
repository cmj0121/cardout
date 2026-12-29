// The creation pass: the GitHub issues of the cards waiting for one.

package issuesync

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

// createGap is the least time between two creates in one repository.
var createGap = time.Second

// createBudget is how many creates one credential starts at most within each window, all its
// repositories together, the longest window last. GitHub documents about 80 a minute and 500 an hour,
// of every write that makes content: the comments need their share.
var createBudget = []struct {
	n      int
	window time.Duration
}{{30, time.Minute}, {300, time.Hour}}

const (
	// createPerRepo and createLimit bound one creation pass, a repository and in all.
	createPerRepo = 5
	createLimit   = 1000
	// listLag is how long after a create was started GitHub's list may still lack its issue.
	listLag = time.Minute
	// refusedWait is the wait after an answer only a change on the card can turn.
	refusedWait = 24 * time.Hour
	// longestHold bounds how long a failure that stopped a repository puts off its cards, and so how
	// long after its cause is gone the repository goes on.
	longestHold = time.Hour
	// warnEvery is the least time between two warnings of one repository stopped for one reason.
	warnEvery = time.Hour
)

// createAll starts one creation pass: each repository with a due card, through the pool, creates the
// issues of at most createPerRepo of them. It does not wait for them, so a slow workspace holds up no
// other. A repository still queued reads its due cards only once it runs, and one still running asks
// for another pass when it is done. What is left waits for the next turn, which the changes this one
// publishes bring on at once.
func (s *Syncer) createAll(ctx context.Context) {
	s.pruneBudget()
	due, err := s.st.IssueCreateDue(ctx, "", 1, createLimit)
	if err != nil {
		s.notListed(ctx, err)
		return
	}
	for _, d := range due {
		ran := false
		s.inRepo(ctx, "issue create", s.makers, d.Workspace, d.Repo, true, func(ctx context.Context) {
			if ran {
				signal(s.creates) // a pass found it running; a new one lets other repositories have the slot first
				return
			}
			ran = true
			cards, err := s.st.IssueCreateDue(ctx, d.Repo, createPerRepo, createPerRepo)
			if err != nil {
				s.notListed(ctx, err)
				return
			}
			if len(cards) > 0 {
				s.createRepo(ctx, d.Repo, cards)
			}
		})
	}
	s.countWaiting(ctx)
}

// notListed logs that the due cards could not be read, unless ctx ended.
func (s *Syncer) notListed(ctx context.Context, err error) {
	if ctx.Err() == nil {
		s.logger.Error().Err(err).Msg("issue create: list due cards")
	}
}

// countWaiting tells the observer how many cards wait for their issue.
func (s *Syncer) countWaiting(ctx context.Context) {
	if s.obs.Waiting == nil {
		return
	}
	n, err := s.st.IssuesWaiting(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Error().Err(err).Msg("issue create: count waiting cards")
		}
		return
	}
	s.obs.Waiting(n)
}

// count tells the observer of one result.
func (s *Syncer) count(result string) {
	if s.obs.Create != nil {
		s.obs.Create(result)
	}
}

// createRepo creates the issues of cards, all of repository hash, one at a time. A rate limit or a
// spent budget holds the whole repository, counting no attempt. After any other failure but the
// refusal of one card's issue, GitHub is not asked again: the remaining cards would meet it too, and
// record it, and the repository's other waiting cards are held until the next try, unless the failure
// is a look with too much to go through. A create left unanswered may be its card's own doing, so only
// the second in a row counts as such.
func (s *Syncer) createRepo(ctx context.Context, hash string, cards []core.IssueCreate) {
	t := s.target(ctx, hash)
	if core.CodeOf(t.err) == core.NotApproved {
		return // closed since the cards were listed: IssueCreateDue lists them again once approved
	}
	// The cards never tried go first, then those with the least to look through: a card whose
	// look keeps failing stops no other one.
	slices.SortStableFunc(cards, func(a, b core.IssueCreate) int {
		switch {
		case a.TriedAt == nil && b.TriedAt == nil:
			return 0
		case a.TriedAt == nil:
			return -1
		case b.TriedAt == nil:
			return 1
		}
		return b.TriedAt.Compare(*a.TriedAt)
	})
	stop := t.err
	affected, next := 0, time.Time{} // the cards that recorded stop, and when the first is tried again
	unanswered := 0                  // creates in a row
	for _, d := range cards {
		if ctx.Err() != nil {
			break
		}
		if d.TriedAt != nil && s.now().Sub(*d.TriedAt) < listLag {
			continue // too early to look for its issue; a later tick does
		}
		maybe := d.TriedAt != nil
		err := stop
		if err == nil {
			maybe, err = s.createCard(ctx, t, d)
		}
		if err == nil {
			unanswered = 0
			continue
		}
		if e, ok := errors.AsType[budgetError](err); ok {
			s.logger.Debug().Str("repo", hash).Time("until", e.until).Msg("issue create: budget spent, repository held")
			s.count(ResultHeld)
			s.hold(ctx, hash, e.until, "")
			return
		}
		reason, until := readReason(err)
		if reason == gitsrc.ReasonRateLimited {
			s.creds.RateLimited(t.installation, err)
			refused := ""
			if !maybe {
				refused = d.Key
			}
			if until.IsZero() {
				until = s.now().Add(syncBackoff(1))
			}
			s.count(ResultHeld)
			s.stopped(hash, err, s.hold(ctx, hash, until, refused), until)
			return
		}
		if _, ok := errors.AsType[unansweredError](err); ok {
			unanswered++
		} else {
			unanswered = 0
		}
		if reason != gitsrc.ReasonUnsupported && unanswered != 1 {
			stop = err
		}
		at := s.createFailed(ctx, d, err, maybe)
		if stop != nil {
			if affected++; next.IsZero() || at.Before(next) {
				next = at
			}
		}
	}
	if affected > 0 {
		if !lookTooLong(stop) {
			if last := s.now().Add(longestHold); next.After(last) {
				next = last
			}
			affected += s.hold(ctx, hash, next, "")
		}
		s.stopped(hash, stop, affected, next)
	}
}

// lookTooLong reports whether err is a look for an issue that had too much to go through, or ran out of
// time doing so: only the cards whose create was started as long ago meet it.
func lookTooLong(err error) bool {
	if _, create := errors.AsType[unansweredError](err); create {
		return false
	}
	reason, _ := readReason(err)
	return reason == gitsrc.ReasonTooLarge || errors.Is(err, errTimeout)
}

// stopCause is why the creates of a repository stopped.
type stopCause struct{ repo, reason string }

// stopped logs that cause ended the pass of repository hash: a warning once per warnEvery and reason.
func (s *Syncer) stopped(hash string, cause error, cards int, next time.Time) {
	reason, _ := readReason(cause)
	if reason == "" {
		reason = createMessage(cause)
	}
	key, now := stopCause{hash, reason}, s.now()
	s.mu.Lock()
	maps.DeleteFunc(s.warned, func(_ stopCause, at time.Time) bool { return now.Sub(at) >= warnEvery })
	_, again := s.warned[key]
	if !again {
		s.warned[key] = now
	}
	s.mu.Unlock()
	ev := s.logger.Warn()
	if again {
		ev = s.logger.Debug()
	}
	ev.Str("repo", hash).Str("reason", reason).Int("cards", cards).Time("next_try", next).Msg("issue create: repository stopped")
}

// credential is whose creates count against one budget: a GitHub App installation, whatever its token
// is now, or else a token, by its SHA-256 fingerprint.
type credential struct {
	installation int64
	token        [sha256.Size]byte
}

// budgetError says the create budget is spent until then.
type budgetError struct{ until time.Time }

func (budgetError) Error() string { return "create budget spent" }

// pruneBudget forgets the creates too old to count against a budget.
func (s *Syncer) pruneBudget() {
	now, longest := s.now(), createBudget[len(createBudget)-1].window
	s.mu.Lock()
	defer s.mu.Unlock()
	for c, began := range s.spent {
		began = slices.DeleteFunc(began, func(at time.Time) bool { return now.Sub(at) >= longest })
		if s.spent[c] = began; len(began) == 0 {
			delete(s.spent, c)
		}
	}
}

// spend takes one create out of the budget of t's credential, or returns a budgetError.
func (s *Syncer) spend(t issueTarget) error {
	c := credential{installation: t.installation}
	if t.installation == 0 {
		c.token = sha256.Sum256([]byte(t.token))
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	began := s.spent[c]
	var until time.Time
	for _, b := range createBudget {
		if len(began) < b.n {
			continue
		}
		if free := began[len(began)-b.n].Add(b.window); free.After(now) && free.After(until) {
			until = free
		}
	}
	if !until.IsZero() {
		return budgetError{until}
	}
	s.spent[c] = append(began, now)
	return nil
}

// unansweredError is a create GitHub did not answer, or not usably: it may have made the issue.
type unansweredError struct{ error }

func (e unansweredError) Unwrap() error { return e.error }

// createCard creates d's issue and links d to it, or to the one an earlier create made without its
// answer arriving. A returned error is GitHub's; maybe says the issue may exist all the same.
func (s *Syncer) createCard(ctx context.Context, t issueTarget, d core.IssueCreate) (maybe bool, err error) {
	key := d.Key
	if d.TriedAt != nil {
		found, ok, err := s.lookup(ctx, t, d)
		if err != nil && ctx.Err() != nil {
			return false, nil // drained: the look is repeated after the restart
		}
		if err != nil {
			return true, err
		}
		if ok {
			s.created(ctx, d, found, ResultFound)
			return false, nil
		}
	}
	if !s.pace(ctx, d.Repo) {
		return false, nil
	}
	// the card as it is now: the pass may have listed it a while ago
	card, err := s.st.GetCard(ctx, key)
	if err != nil {
		s.notStarted(ctx, key, err)
		return false, nil
	}
	if err := s.spend(t); err != nil {
		return false, err
	}
	ok, err := s.st.IssueCreating(ctx, key)
	if err != nil {
		s.notStarted(ctx, key, err)
		return false, nil
	}
	if !ok {
		return false, nil // no longer waiting, or the repository left the mode
	}
	var issue gitsrc.Issue
	err = s.call(ctx, func(c context.Context) (err error) {
		issue, err = s.gh.CreateIssue(c, t.token, t.fullName, issueTitle(card), issueBody(card, d.Nonce))
		return err
	})
	s.mark(d.Repo)
	if err != nil {
		reason, _ := readReason(err)
		// these say that GitHub made none; anything else, no answer in time included, does not
		none := reason == gitsrc.ReasonRateLimited || reason == gitsrc.ReasonAuth ||
			reason == gitsrc.ReasonNotFound || reason == gitsrc.ReasonUnsupported
		if none {
			return false, err
		}
		return true, unansweredError{err}
	}
	s.created(ctx, d, issue, ResultCreated)
	return false, nil
}

// lookup finds the issue an earlier create of d made: the first one ending in d's marker that is not
// older than that create, as anyone can copy the marker into an issue of their own. The end of ctx cuts it short, as nothing is lost with it.
func (s *Syncer) lookup(ctx context.Context, t issueTarget, d core.IssueCreate) (found gitsrc.Issue, ok bool, err error) {
	var issues []gitsrc.Issue
	// several pages, each a request
	err = callWithin(ctx, 3*timeout, func(c context.Context) (err error) {
		issues, err = s.gh.IssuesCreatedSince(c, t.token, t.fullName, d.TriedAt.Add(-core.IssueCreateMargin))
		return err
	})
	if err != nil {
		return found, false, err
	}
	for _, is := range issues {
		key, nonce, marked := core.ParseIssueMarker(is.Body)
		if marked && key == d.Key && nonce == d.Nonce && !is.PullRequest && core.IssueMayBeCreated(is.CreatedAt, *d.TriedAt) && (!ok || is.Number < found.Number) {
			found, ok = is, true
		}
	}
	return found, ok, nil
}

// pace waits until createGap has passed since the last create in repository hash; it reports false
// when ctx ended first.
func (s *Syncer) pace(ctx context.Context, hash string) bool {
	s.mu.Lock()
	last := s.lastCreate[hash]
	s.mu.Unlock()
	if last.IsZero() {
		return ctx.Err() == nil
	}
	t := time.NewTimer(createGap - time.Since(last))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return ctx.Err() == nil
	}
}

// mark notes that a create in repository hash has just ended.
func (s *Syncer) mark(hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastCreate[hash] = time.Now()
}

// errNotRecorded is what the card says of an issue that was created but not linked to it.
var errNotRecorded = errors.New("the created issue could not be recorded; it is looked up later")

// created links d to issue. When that is not recorded, the started create stays on the card and
// the next attempt finds the issue by its marker. result is what to count.
func (s *Syncer) created(ctx context.Context, d core.IssueCreate, issue gitsrc.Issue, result string) {
	key := d.Key
	err := s.st.IssueCreated(context.WithoutCancel(ctx), key, core.Issue{Number: issue.Number, URL: issue.URL})
	switch code := core.CodeOf(err); {
	case err == nil || code == core.NotFound: // linked, or the card is gone
		s.count(result)
	case code == core.Conflict:
		s.count(result)
		s.logger.Warn().Err(err).Str("card", key).Msg("issue create: the card gets no issue")
	default:
		s.logger.Error().Err(err).Str("card", key).Int("issue", issue.Number).Msg("issue create: issue not recorded")
		s.createFailed(ctx, d, errNotRecorded, true)
	}
}

// notStarted logs that the create of key could not start, unless the card is gone or ctx ended.
func (s *Syncer) notStarted(ctx context.Context, key string, err error) {
	if ctx.Err() == nil && core.CodeOf(err) != core.NotFound {
		s.logger.Error().Err(err).Str("card", key).Msg("issue create: not started")
	}
}

// hold makes the waiting cards of repository hash due no earlier than until and returns how many that
// put off. refused is the card whose create a rate limit refused, "" for none.
func (s *Syncer) hold(ctx context.Context, hash string, until time.Time, refused string) int {
	n, err := s.st.IssueCreateHold(context.WithoutCancel(ctx), hash, until, refused)
	if err != nil {
		s.logger.Error().Err(err).Str("repo", hash).Msg("issue create: hold not recorded")
	}
	return n
}

// createFailed records the failed create of d and returns when the next one is due; maybe keeps its
// start.
func (s *Syncer) createFailed(ctx context.Context, d core.IssueCreate, cause error, maybe bool) time.Time {
	msg := createMessage(cause)
	wait := syncBackoff(d.Attempts + 1)
	switch reason, _ := readReason(cause); reason {
	case gitsrc.ReasonNotFound:
		wait = longestHold
	case gitsrc.ReasonUnsupported:
		wait = refusedWait
	}
	next := s.now().Add(wait)
	s.count(ResultFailed)
	s.logger.Debug().Str("card", d.Key).Int("attempts", d.Attempts+1).Str("reason", msg).Dur("retry_in", wait).Msg("issue create failed")
	if err := s.st.IssueCreateFailed(context.WithoutCancel(ctx), d.Key, msg, next, maybe); err != nil {
		s.logger.Error().Err(err).Str("card", d.Key).Msg("issue create: failure not recorded")
	}
	return next
}

// readReason returns the reason of a ReadError and when its rate limit ends; "" for another error.
func readReason(err error) (reason string, until time.Time) {
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		return e.Reason, e.Until
	}
	return "", time.Time{}
}

// createMessage is syncMessage for a failed create.
func createMessage(err error) string {
	switch reason, _ := readReason(err); reason {
	case gitsrc.ReasonNotFound:
		return "GitHub cannot find the repository, its issues are turned off, or the token cannot reach it"
	case gitsrc.ReasonUnsupported:
		return "GitHub refused to create the issue; it is tried again once a day"
	case gitsrc.ReasonTooLarge:
		return "too many issues were opened since to tell whether the issue was already created; it is tried again later; importing the repository's issues links it if it was"
	}
	return syncMessage(err)
}
