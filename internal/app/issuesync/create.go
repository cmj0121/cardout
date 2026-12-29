// The creation pass: the GitHub issues of the cards waiting for one.

package issuesync

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

// createGap is the least time between two creates in one repository.
var createGap = time.Second

const (
	// createPerRepo and createLimit bound one creation pass, a repository and in all.
	createPerRepo = 20
	createLimit   = 1000
	// lookupMargin is how long before a create was started the look for its issue begins: the
	// clocks of GitHub and of this server differ.
	lookupMargin = 5 * time.Minute
	// listLag is how long after a create was started GitHub's list may still lack its issue.
	listLag = time.Minute
	// refusedWait is the wait after an answer only a change at GitHub or on the card can turn.
	refusedWait = 24 * time.Hour
)

// createAll creates the issues of the due cards once, at most createPerRepo a repository: each
// repository's cards in order, the repositories through the pool. What is left waits for the next
// turn, which the changes this one publishes bring on at once.
func (s *Syncer) createAll(ctx context.Context) {
	due, err := s.st.IssueCreateDue(ctx, createPerRepo, createLimit)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Error().Err(err).Msg("issue create: list due cards")
		}
		return
	}
	for len(due) > 0 {
		hash := due[0].Card.Repo
		n := slices.IndexFunc(due, func(d core.IssueCreate) bool { return d.Card.Repo != hash })
		if n < 0 {
			n = len(due)
		}
		cards := due[:n]
		due = due[n:]
		s.inRepo(ctx, "issue create", s.makers, cards[0].Workspace, hash, func(ctx context.Context) { s.createRepo(ctx, hash, cards) })
	}
	s.makers.Wait()
}

// createRepo creates the issues of cards, all of repository hash, one at a time. A rate limit holds
// the whole repository, counting no attempt. After any other failure but the refusal of one card's
// issue, GitHub is not asked again: the remaining cards would meet it too, and record it. A create
// left unanswered may be its card's own doing, so only the second in a row counts as such.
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
	unanswered := 0 // creates in a row
	for _, d := range cards {
		if ctx.Err() != nil {
			return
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
		reason, until := readReason(err)
		if reason == gitsrc.ReasonRateLimited {
			s.creds.RateLimited(t.installation, err)
			refused := ""
			if !maybe {
				refused = d.Card.Key
			}
			s.hold(ctx, hash, until, refused)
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
		s.createFailed(ctx, d, err, maybe)
	}
}

// unansweredError is a create GitHub did not answer, or not usably: it may have made the issue.
type unansweredError struct{ error }

func (e unansweredError) Unwrap() error { return e.error }

// createCard creates d's issue and links d to it, or to the one an earlier create made without its
// answer arriving. A returned error is GitHub's; maybe says the issue may exist all the same.
func (s *Syncer) createCard(ctx context.Context, t issueTarget, d core.IssueCreate) (maybe bool, err error) {
	key := d.Card.Key
	if d.TriedAt != nil {
		found, ok, err := s.lookup(ctx, t, d)
		if err != nil && ctx.Err() != nil {
			return false, nil // drained: the look is repeated after the restart
		}
		if err != nil {
			return true, err
		}
		if ok {
			s.created(ctx, d, found)
			return false, nil
		}
	}
	if !s.pace(ctx, d.Card.Repo) {
		return false, nil
	}
	// the card as it is now: the pass may have listed it a while ago
	card, err := s.st.GetCard(ctx, key)
	if err != nil {
		s.notStarted(ctx, key, err)
		return false, nil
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
	s.mark(d.Card.Repo)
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
	s.created(ctx, d, issue)
	return false, nil
}

// lookup finds the issue an earlier create of d made: the first one ending in d's marker. The end of
// ctx cuts it short, as nothing is lost with it.
func (s *Syncer) lookup(ctx context.Context, t issueTarget, d core.IssueCreate) (found gitsrc.Issue, ok bool, err error) {
	var issues []gitsrc.Issue
	// several pages, each a request
	err = callWithin(ctx, 3*timeout, func(c context.Context) (err error) {
		issues, err = s.gh.IssuesSince(c, t.token, t.fullName, d.TriedAt.Add(-lookupMargin))
		return err
	})
	if err != nil {
		return found, false, err
	}
	for _, is := range issues {
		key, nonce, marked := core.ParseIssueMarker(is.Body)
		if marked && key == d.Card.Key && nonce == d.Nonce && !is.PullRequest && (!ok || is.Number < found.Number) {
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
// the next attempt finds the issue by its marker.
func (s *Syncer) created(ctx context.Context, d core.IssueCreate, issue gitsrc.Issue) {
	key := d.Card.Key
	err := s.st.IssueCreated(context.WithoutCancel(ctx), key, core.Issue{Number: issue.Number, URL: issue.URL})
	switch code := core.CodeOf(err); {
	case err == nil || code == core.NotFound: // linked, or the card is gone
	case code == core.Conflict:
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

// hold makes the waiting cards of repository hash due no earlier than until, a minute from now when
// that is unknown. refused is the card whose create the limit refused, "" for none.
func (s *Syncer) hold(ctx context.Context, hash string, until time.Time, refused string) {
	if until.IsZero() {
		until = s.now().Add(syncBackoff(1))
	}
	s.logger.Debug().Str("repo", hash).Time("until", until).Msg("issue create: rate limit, repository held")
	if err := s.st.IssueCreateHold(context.WithoutCancel(ctx), hash, until, refused); err != nil {
		s.logger.Error().Err(err).Str("repo", hash).Msg("issue create: hold not recorded")
	}
}

// createFailed records the failed create of d and when the next one is due; maybe keeps its start.
func (s *Syncer) createFailed(ctx context.Context, d core.IssueCreate, cause error, maybe bool) {
	msg := createMessage(cause)
	wait := syncBackoff(d.Attempts + 1)
	if reason, _ := readReason(cause); reason == gitsrc.ReasonNotFound || reason == gitsrc.ReasonUnsupported {
		wait = refusedWait
	}
	ev := s.logger.Debug()
	if d.Attempts == 0 {
		ev = s.logger.Warn()
	}
	ev.Str("card", d.Card.Key).Int("attempts", d.Attempts+1).Str("reason", msg).Dur("retry_in", wait).Msg("issue create failed")
	if err := s.st.IssueCreateFailed(context.WithoutCancel(ctx), d.Card.Key, msg, s.now().Add(wait), maybe); err != nil {
		s.logger.Error().Err(err).Str("card", d.Card.Key).Msg("issue create: failure not recorded")
	}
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
		return "too many issues changed to tell whether the issue was already created; it is tried again later; importing the repository's issues links it if it was"
	}
	return syncMessage(err)
}
