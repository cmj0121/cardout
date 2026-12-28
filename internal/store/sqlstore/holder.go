// The holder's moves of a picked card: release, renew, status, verify, pass and block.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
)

// holderWrite runs fn on a card held by by and returns the card afterwards.
func (s *SQL) holderWrite(ctx context.Context, key string, by core.Actor, fn func(tx *sql.Tx, c core.Card, by core.Actor) error) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, by, err := s.held(ctx, tx, key, by)
		if err != nil {
			return err
		}
		if err := fn(tx, c, by); err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

// holderMove is holderWrite for a move that may hand the card over: fn makes it and returns the
// card as moved.
func (s *SQL) holderMove(ctx context.Context, key string, by core.Actor, fn func(tx *sql.Tx, c core.Card, by core.Actor) (core.Card, error)) (core.Card, error) {
	handedOver := false
	card, err := s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		moved, err := fn(tx, c, by)
		if err != nil {
			return err
		}
		handedOver, err = s.handOver(ctx, tx, c, moved, by)
		return err
	})
	card.HandedOver = handedOver
	return card, err
}

// handOver ends by's pick on c, moved to moved, when the move changed who the card is for and by is
// not it, and reports whether it did. A card moved to no step (blocked) is not handed over.
func (s *SQL) handOver(ctx context.Context, tx *sql.Tx, c, moved core.Card, by core.Actor) (bool, error) {
	if moved.Step == nil {
		return false, nil
	}
	oldAgent, oldModel := c.PickPair()
	agent, model := moved.PickPair()
	if core.EqualPtr(agent, oldAgent) && core.EqualPtr(model, oldModel) ||
		core.AgentMatches(agent, by.Name) && core.ModelMatches(model, core.Deref(c.Pick.Model)) {
		return false, nil
	}
	if moved.Status == "verifying" && c.Branch == nil && !c.Routine {
		return false, core.Errorf(core.Invalid, "%s has no branch to hand over: push it and record it with card_link first", c.Key)
	}
	var who []string
	if agent != nil {
		who = append(who, *agent+" agents")
	}
	if model != nil {
		who = append(who, "model "+*model)
	}
	text := fmt.Sprintf("Handed over: the %s step is for %s", moved.Step.Name, strings.Join(who, " on "))
	return true, s.endPick(ctx, tx, c.Key, text, by)
}

// endPick logs text as a release by the holder and drops its pick.
func (s *SQL) endPick(ctx context.Context, tx *sql.Tx, key, text string, by core.Actor) error {
	if err := s.touch(ctx, tx, key, by, "release", text, "", ""); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, s.q("UPDATE cards SET "+clearPick+" WHERE key = ?"), key)
	return err
}

// reportSkills checks the skills by reports on c leaving its step and logs them, if any: as a link,
// since the issue sync posts every comment to the card's GitHub issue.
func (s *SQL) reportSkills(ctx context.Context, tx *sql.Tx, c core.Card, reported []string, by core.Actor) error {
	skills, err := core.CheckReport(c.Key, c.Step, reported)
	if err != nil || len(skills) == 0 || c.Step == nil {
		return err
	}
	return s.touch(ctx, tx, c.Key, by, "link", fmt.Sprintf("Skills run in the %s step: %s", c.Step.Name, strings.Join(skills, ", ")), "", "")
}

func (s *SQL) ReleaseCard(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		if err := core.CheckLength(text, "comment", core.MaxEventText); err != nil {
			return err
		}
		body := strings.TrimSpace(text)
		if body == "" {
			body = "Released"
		}
		return s.endPick(ctx, tx, key, body, by)
	})
}

func (s *SQL) RenewCard(ctx context.Context, key string, by core.Actor) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		if err := s.touch(ctx, tx, key, by, "renew", "Renewed", "", ""); err != nil {
			return err
		}
		return s.renew(ctx, tx, key)
	})
}

func (s *SQL) SetStatus(ctx context.Context, key, to, text string, by core.Actor, skills ...string) (core.Card, error) {
	return s.holderMove(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) (core.Card, error) {
		empty, err := s.isEmptyGoal(ctx, tx, c)
		if err != nil {
			return c, err
		}
		if empty && (c.Status != "queued" || to != "planning") {
			return c, core.Errorf(core.Invalid, "an empty epic or story is planned and filed, not built: it moves only from queued to planning")
		}
		if core.IsGoal(c) && !empty {
			return c, core.Errorf(core.Invalid, "an epic's or story's status is derived: pass or block its goal verification")
		}
		if core.HolderMoves[c.Status] != to {
			return c, core.Errorf(core.Invalid, "cannot move %s to %s", c.Status, to)
		}
		body, err := core.RequireText(text, "comment", core.MaxEventText)
		if err != nil {
			return c, err
		}
		if c.Status == "planning" || c.Status == "processing" {
			if err := s.reportSkills(ctx, tx, c, skills, by); err != nil {
				return c, err
			}
		}
		extra := keepLease
		if c.Status == "verifying" {
			extra += resetMerge
		}
		return s.setStatus(ctx, tx, c, to, "status", body, by, extra)
	})
}

func (s *SQL) FailVerify(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return s.holderMove(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) (core.Card, error) {
		if core.IsGoal(c) {
			return c, core.Errorf(core.Invalid, "a goal verification that fails blocks the epic or story: use card_block with the gaps")
		}
		if c.Status != "verifying" {
			return c, core.Errorf(core.Invalid, "only a verifying card can fail verification")
		}
		body, err := core.RequireText(text, "comment", core.MaxEventText)
		if err != nil {
			return c, err
		}
		r, err := s.rules(ctx, tx, c.Repo)
		if err != nil {
			return c, err
		}
		n := c.VerifyFailures + 1
		to, extra := "processing", keepLease
		if n >= r.MaxRetries {
			to, extra = "blocked", dropPick
		}
		return s.setStatusCause(ctx, tx, c, to, core.BlockRetryLimit, "fail", body, by, extra+resetMerge+fmt.Sprintf(", verify_failures = %d", n))
	})
}

func (s *SQL) RequestChanges(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return s.holderMove(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) (core.Card, error) {
		if core.IsGoal(c) {
			return c, core.Errorf(core.Invalid, "an epic or story has no pull request to review")
		}
		if c.Status != "verifying" {
			return c, core.Errorf(core.Invalid, "only a verifying card can get requested changes")
		}
		body, err := core.RequireText(text, "comment", core.MaxEventText)
		if err != nil {
			return c, err
		}
		r, err := s.rules(ctx, tx, c.Repo)
		if err != nil {
			return c, err
		}
		n := c.ReviewRounds + 1
		rounds := fmt.Sprintf(", review_rounds = %d", n)
		if n >= r.MaxReviewRounds {
			// the notice is an event of its own, so the reviewer's comment keeps its whole limit
			b, err := s.setStatusCause(ctx, tx, c, "blocked", core.BlockReviewLimit, "block", body, by, dropPick+resetMerge+rounds)
			if err != nil {
				return c, err
			}
			return b, s.logEvent(ctx, tx, c.Key, b.UpdatedAt, core.System, "block",
				fmt.Sprintf("Review round limit reached: changes requested %d of %d times (blocked.max_review_rounds); a human decides what happens next.",
					n, r.MaxReviewRounds), "", "")
		}
		return s.setStatus(ctx, tx, c, "processing", "status", body, by, keepLease+resetMerge+rounds)
	})
}

func (s *SQL) PassCard(ctx context.Context, key, text string, by core.Actor, skills ...string) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		if c.Status != "verifying" {
			return core.Errorf(core.Invalid, "only a verifying card can pass")
		}
		body, err := core.RequireText(text, "comment", core.MaxEventText)
		if err != nil {
			return err
		}
		if err := s.reportSkills(ctx, tx, c, skills, by); err != nil {
			return err
		}
		if core.IsGoal(c) {
			_, err := s.setStatus(ctx, tx, c, "merged", "pass", body, by, dropPick+", passed_at = ?2")
			return err
		}
		if err := s.touch(ctx, tx, key, by, "pass", body, "", ""); err != nil {
			return err
		}
		if c.Routine && c.Branch == nil && c.PR == nil {
			return s.reinitRoutine(ctx, tx, c, "Round passed without a branch or pull request", by)
		}
		_, err = tx.ExecContext(ctx,
			s.q("UPDATE cards SET passed_at = updated_at, merge_due_at = updated_at, merge_checks = 0, lease_at = updated_at WHERE key = ?"), key)
		return err
	})
}

func (s *SQL) BlockCard(ctx context.Context, key, text, cause string, by core.Actor) (core.Card, error) {
	cause, err := core.AgentBlockCause(cause)
	if err != nil {
		return core.Card{}, err
	}
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		body, err := core.RequireText(text, "reason", core.MaxEventText)
		if err != nil {
			return err
		}
		_, err = s.setStatusCause(ctx, tx, c, "blocked", cause, "block", body, by, dropPick)
		return err
	})
}
