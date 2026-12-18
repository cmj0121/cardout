// Closing cards and unblocking them.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/cmj0121/cardout/internal/core"
)

func (s *SQL) CloseCard(ctx context.Context, key, text string, by core.Actor) (core.Closed, error) {
	return s.closeCard(ctx, key, text, false, by)
}

func (s *SQL) CloseLanded(ctx context.Context, key, text string, by core.Actor) (core.Closed, error) {
	return s.closeCard(ctx, key, text, true, by)
}

// closeCard closes key. A close of a card that never merged blocks the open cards stacked on it,
// unless landed says its trailer is on the default branch: then the passed ones start their merge
// checks over, as they do when the base merges.
func (s *SQL) closeCard(ctx context.Context, key, text string, landed bool, by core.Actor) (core.Closed, error) {
	out := core.Closed{StackedRestarted: []string{}}
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, held, err := s.actorWritable(ctx, tx, key, by)
		if err != nil {
			return err
		}
		by = held
		if c.Status == "closed" || (c.Status == "merged" && !by.Person()) {
			return core.Errorf(core.Forbidden, "cannot close a %s card", c.Status)
		}
		reason, err := core.RequireText(text, "reason", core.MaxEventText)
		if err != nil {
			return err
		}
		_, out.StackedBlocked, err = s.moveStatus(ctx, tx, c, "closed", core.BlockUnknown, "close", reason, by, dropPick, !landed)
		if err != nil {
			return err
		}
		if landed && c.Status != "merged" {
			out.StackedRestarted, err = s.restartStacked(ctx, tx, c.Key,
				fmt.Sprintf("Base %s landed on the default branch and was closed; merge checks start over", c.Key), by)
			if err != nil {
				return err
			}
		}
		out.Card, err = s.fullCard(ctx, tx, c.Key)
		return err
	})
	return out, err
}

func (s *SQL) CloseMerged(ctx context.Context, repo, text string, by core.Actor) ([]core.Card, error) {
	if !by.Person() {
		return nil, core.Errorf(core.Forbidden, "only a human can close merged cards")
	}
	reason, err := core.RequireText(text, "reason", core.MaxEventText)
	if err != nil {
		return nil, err
	}
	out := []core.Card{}
	err = s.write(ctx, repo, func(tx *sql.Tx) error {
		if err := s.mustRepo(ctx, tx, repo); err != nil {
			return err
		}
		cards, err := s.ranked(ctx, tx, repo)
		if err != nil {
			return err
		}
		for _, c := range cards {
			if c.Status != "merged" {
				continue
			}
			closed, err := s.setStatus(ctx, tx, c, "closed", "close", reason, by, dropPick)
			if err != nil {
				return err
			}
			out = append(out, closed)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *SQL) Unblock(ctx context.Context, key, to, text string, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		if c.Status != "blocked" {
			return core.Errorf(core.Forbidden, "only a blocked card can be unblocked")
		}
		if core.IsGoal(c) {
			return s.unblockGoal(ctx, tx, c, to, text, by, &card)
		}
		if !slices.Contains(core.Statuses, to) || to == "merged" || to == "blocked" {
			return core.Errorf(core.Invalid, "cannot unblock to %s", to)
		}
		reason, err := core.RequireText(text, "reason", core.MaxEventText)
		if err != nil {
			return err
		}
		if to == "queued" {
			if err := s.approved(ctx, tx, c.Repo); err != nil {
				return err
			}
		}
		if _, err = s.setStatus(ctx, tx, c, to, "status", reason, by, dropPick+resetMerge+", verify_failures = 0, review_rounds = 0"); err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}
