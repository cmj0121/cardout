// The merge check's queries: what is due, and recording what landed.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

var shaPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// SetVerifyBase records the default-branch head at the card's move to verifying; nil clears it. No event is logged.
func (s *SQL) SetVerifyBase(ctx context.Context, key string, sha *string) error {
	if sha != nil && !shaPattern.MatchString(*sha) {
		return core.Errorf(core.Invalid, "verify base must be a 40 or 64 hex digit commit SHA")
	}
	return s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.q("UPDATE cards SET verify_base = ? WHERE key = ?"), sha, key)
		return mustAffect(res, err, "card %s not found", key)
	})
}

func (s *SQL) MergeDue(ctx context.Context, repo string) ([]core.Card, []string, error) {
	var due []core.Card
	open := []string{}
	err := s.read(ctx, func(q querier) error {
		if err := s.mustRepo(ctx, q, repo); err != nil {
			return err
		}
		var err error
		due, err = s.loadCards(ctx, q,
			"repo = ? AND type IN ('task', 'bug') AND (status = 'verifying' AND passed_at IS NOT NULL AND merge_due_at <= ? OR "+
				awaitingRules+") AND NOT "+waiting,
			repo, s.stamp())
		if err != nil {
			return err
		}
		open, err = s.keys(ctx, q,
			"repo = ? AND type IN ('task', 'bug') AND status IN ('initial', 'queued', 'planning', 'processing', 'verifying')", repo)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return due, open, nil
}

// waiting matches a card stacked on a base that has not merged (nor been closed): its merge
// check waits for the base, so it is not due and counts no check.
const waiting = "EXISTS (SELECT 1 FROM cards b WHERE b.key = cards.stacked_on AND b.status NOT IN ('merged', 'closed'))"

// awaitingRules matches a card blocked while its rules change waits on a human's review: the
// merge check scans it on every check, counting none, and merges it once its trailer lands.
const awaitingRules = "status = 'blocked' AND block_cause = '" + core.BlockRulesChange + "'"

func (s *SQL) MergeReport(ctx context.Context, repo string, landed, checked []string, by core.Actor) (core.MergeResult, error) {
	scan := core.MergeScan{Checked: checked}
	for _, k := range landed {
		scan.Landed = append(scan.Landed, core.Landing{Key: k})
	}
	return s.mergeReport(ctx, repo, scan, false, by)
}

func (s *SQL) MergeCheck(ctx context.Context, repo string, scan core.MergeScan, by core.Actor) (core.MergeResult, error) {
	return s.mergeReport(ctx, repo, scan, true, by)
}

// mergeReport merges scan's landed cards and counts a check for its other checked cards. With
// strict a landed card must be passed, verifying and still have the verify base it was scanned from.
func (s *SQL) mergeReport(ctx context.Context, repo string, scan core.MergeScan, strict bool, by core.Actor) (core.MergeResult, error) {
	by, err := core.WorkerActor(by)
	if err != nil {
		return core.MergeResult{}, err
	}
	res := core.MergeResult{Merged: []string{}, Counted: []string{}, Blocked: []string{}, Skipped: []string{}, Restarted: []string{}}
	err = s.write(ctx, repo, func(tx *sql.Tx) error {
		if err := s.mustRepo(ctx, tx, repo); err != nil {
			return err
		}
		r, err := s.rules(ctx, tx, repo)
		if err != nil {
			return err
		}
		// load returns the repo's task or bug with key, or ok false when there is none.
		load := func(key string) (core.Card, bool, error) {
			c, err := s.writable(ctx, tx, key)
			if core.CodeOf(err) == core.NotFound {
				return c, false, nil
			}
			if err != nil {
				return c, false, err
			}
			return c, c.Repo == repo && (c.Type == "task" || c.Type == "bug"), nil
		}
		landed := make([]string, len(scan.Landed))
		for i, l := range scan.Landed {
			key := l.Key
			landed[i] = key
			c, ok, err := load(key)
			if err != nil {
				return err
			}
			if ok {
				ok = core.Mergeable(c, strict) && (!strict || core.EqualPtr(c.VerifyBase, l.Base))
			}
			if !ok {
				res.Skipped = append(res.Skipped, key)
				continue
			}
			merged, err := s.setStatus(ctx, tx, c, "merged", "merge", "Landed on "+r.DefaultBranch, by, dropPick)
			if err != nil {
				return err
			}
			if c.Routine {
				if err := s.reinitRoutine(ctx, tx, merged, "Round landed on "+r.DefaultBranch, by); err != nil {
					return err
				}
			}
			res.Merged = append(res.Merged, key)
			restarted, err := s.restartStacked(ctx, tx, key, fmt.Sprintf("Base %s merged; merge checks start over", key), by)
			if err != nil {
				return err
			}
			res.Restarted = append(res.Restarted, restarted...)
		}
		for _, key := range scan.Checked {
			if slices.Contains(landed, key) {
				continue
			}
			c, ok, err := load(key)
			if err != nil {
				return err
			}
			now := s.now().UTC()
			at := now.Format(core.TimeLayout)
			if ok {
				ok = c.Status == "verifying" && c.PassedAt != nil && c.MergeDueAt != nil && *c.MergeDueAt <= at &&
					!slices.Contains(res.Restarted, key)
			}
			if ok && c.StackedOn != nil {
				wait, err := s.keys(ctx, tx, "key = ? AND "+waiting, key)
				if err != nil {
					return err
				}
				ok = len(wait) == 0
			}
			if !ok {
				res.Skipped = append(res.Skipped, key)
				continue
			}
			note := ""
			if scan.Notes[key] != "" {
				note = "; " + scan.Notes[key]
			}
			n := c.MergeChecks + 1
			if n >= r.MergeLimit {
				text := fmt.Sprintf("Not landed after %d merge checks", n) + note
				if _, err := s.setStatusCause(ctx, tx, c, "blocked", core.BlockMergeLimit, "block", text, by, dropPick+fmt.Sprintf(", merge_checks = %d", n)); err != nil {
					return err
				}
				res.Blocked = append(res.Blocked, key)
				continue
			}
			next := now.Add(time.Duration(r.MergeInterval) * time.Minute).Format(core.TimeLayout)
			if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET updated_at = ?, merge_checks = ?, merge_due_at = ? WHERE key = ?"), at, n, next, key); err != nil {
				return err
			}
			if err := s.logEvent(ctx, tx, key, at, by, "merge", fmt.Sprintf("Not landed (check %d of %d)", n, r.MergeLimit)+note, "", ""); err != nil {
				return err
			}
			res.Counted = append(res.Counted, key)
		}
		return nil
	})
	if err != nil {
		return core.MergeResult{}, err
	}
	return res, nil
}
