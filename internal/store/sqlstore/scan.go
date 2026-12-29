// Loading cards from their rows, with the derived fields a stored row lacks.

package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// cardCols is the columns scanCards reads, in its order.
const cardCols = "key, repo, id, type, status, subject, summary, ac, parent, rank, pick_at, pick_agent, branch, pr, created_at, updated_at, " +
	"lease_at, passed_at, verify_failures, review_rounds, merge_checks, merge_due_at, verify_base, agent, model, issue_number, issue_url, " +
	"issue_sync_error, issue_sync_attempts, issue_sync_at, issue_nonce IS NOT NULL, stacked_on, depends_on, block_cause, pick_model, routine, round, " +
	"queue_at, queue_actor_kind, queue_actor_name, block_at, block_actor_kind, block_actor_name, block_text, steps"

func (s *SQL) mustFind(ctx context.Context, q querier, key string) (core.Card, error) {
	cards, err := s.loadCards(ctx, q, "key = ?", key)
	if err != nil {
		return core.Card{}, err
	}
	if len(cards) == 0 {
		return core.Card{}, core.Errorf(core.NotFound, "card %s not found", key)
	}
	return cards[0], nil
}

// fullCard is mustFind with the card's activity, for a method that returns one card.
func (s *SQL) fullCard(ctx context.Context, q querier, key string) (core.Card, error) {
	c, err := s.mustFind(ctx, q, key)
	if err != nil {
		return core.Card{}, err
	}
	c.Activity, err = s.exportActivity(ctx, q, key)
	return c, err
}

func (s *SQL) ranked(ctx context.Context, q querier, repo string) ([]core.Card, error) {
	return s.loadCards(ctx, q, "repo = ?", repo)
}

// loadCards returns the cards matching where in rank order, each with an epic's or story's
// derived status and the step it is in, and without its activity (see fullCard).
func (s *SQL) loadCards(ctx context.Context, q querier, where string, args ...any) ([]core.Card, error) {
	where = "(" + where + ")" + hashScope(ctx, "repo")
	rules := s.rulesOnce(ctx, q)
	cards, err := s.scanCards(ctx, q, rules, "SELECT "+cardCols+", (SELECT p.type FROM cards AS p WHERE p.key = cards.parent) FROM cards WHERE "+where+" ORDER BY rank, id", args...)
	if err != nil {
		return nil, err
	}
	statuses := map[string]map[string]string{}
	derived := map[string]map[string]bool{}
	for i := range cards {
		c := &cards[i]
		if (c.Type != "epic" && c.Type != "story") || c.Status == "closed" {
			continue
		}
		m, ok := statuses[c.Repo]
		if !ok {
			if m, derived[c.Repo], err = s.effective(ctx, q, c.Repo); err != nil {
				return nil, err
			}
			statuses[c.Repo] = m
		}
		c.Status, c.Derived = m[c.Key], derived[c.Repo][c.Key]
	}
	for i := range cards {
		if cards[i].Status != "blocked" {
			cards[i].BlockCause, cards[i].LastBlock = nil, nil
		}
		if core.StepOf(cards[i]) == "" {
			continue
		}
		r, err := rules(cards[i].Repo)
		if err != nil {
			return nil, err
		}
		cards[i].Step = core.ResolveStep(cards[i], r)
	}
	return cards, nil
}

// rulesOnce returns s.rules reading each repository's rules at most once.
func (s *SQL) rulesOnce(ctx context.Context, q querier) func(repo string) (core.Rules, error) {
	read := map[string]core.Rules{}
	return func(repo string) (core.Rules, error) {
		r, ok := read[repo]
		if ok {
			return r, nil
		}
		r, err := s.rules(ctx, q, repo)
		if err == nil {
			read[repo] = r
		}
		return r, err
	}
}

func (s *SQL) scanCards(ctx context.Context, q querier, rules func(repo string) (core.Rules, error), query string, args ...any) ([]core.Card, error) {
	rows, err := q.QueryContext(ctx, s.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	cards := []core.Card{}
	var leases []sql.NullString
	for rows.Next() {
		var c core.Card
		var ac string
		var pickAt, pickAgent, leaseAt, issueURL sql.NullString
		var pickModel *string
		var issueNumber sql.NullInt64
		var syncError, syncAt sql.NullString
		var syncAttempts int
		var wantsIssue bool
		var deps, parentType sql.NullString
		var queueAt, queueKind, queueName, blockAt, blockKind, blockName, blockText, steps sql.NullString
		if err := rows.Scan(&c.Key, &c.Repo, &c.ID, &c.Type, &c.Status, &c.Subject, &c.Summary, &ac,
			&c.Parent, &c.Rank, &pickAt, &pickAgent, &c.Branch, &c.PR, &c.CreatedAt, &c.UpdatedAt,
			&leaseAt, &c.PassedAt, &c.VerifyFailures, &c.ReviewRounds, &c.MergeChecks, &c.MergeDueAt, &c.VerifyBase, &c.Agent, &c.Model,
			&issueNumber, &issueURL, &syncError, &syncAttempts, &syncAt, &wantsIssue, &c.StackedOn, &deps, &c.BlockCause, &pickModel, &c.Routine, &c.Round,
			&queueAt, &queueKind, &queueName, &blockAt, &blockKind, &blockName, &blockText, &steps, &parentType); err != nil {
			return nil, err
		}
		if parentType.Valid {
			c.HierarchyViolation = core.NonEmpty(core.Placement(c.Type, &parentType.String))
		}
		c.ShortKey = core.ShortKey(c.ID)
		c.DependsOn, c.WaitingOn, c.ClosedDeps = []string{}, []string{}, []string{}
		if deps.Valid {
			if err := json.Unmarshal([]byte(deps.String), &c.DependsOn); err != nil {
				return nil, fmt.Errorf("card %s depends_on: %w", c.Key, err)
			}
		}
		if steps.Valid {
			if err := json.Unmarshal([]byte(steps.String), &c.Steps); err != nil {
				return nil, fmt.Errorf("card %s steps: %w", c.Key, err)
			}
		}
		var sync *core.SyncState
		if syncError.Valid {
			sync = &core.SyncState{Error: syncError.String, Attempts: syncAttempts, NextAt: syncAt.String}
		}
		if issueNumber.Valid {
			c.Issue = &core.Issue{Number: int(issueNumber.Int64), URL: issueURL.String, Sync: sync}
		} else if wantsIssue {
			c.IssuePending = &core.IssuePending{Sync: sync}
		}
		if err := json.Unmarshal([]byte(ac), &c.AC); err != nil {
			return nil, fmt.Errorf("card %s ac: %w", c.Key, err)
		}
		if c.AC == nil {
			c.AC = []string{}
		}
		if pickAt.Valid {
			c.Pick = &core.Pick{At: pickAt.String, Agent: pickAgent.String, Model: pickModel}
		}
		if queueAt.Valid {
			c.LastQueue = &core.EventRef{At: queueAt.String, Actor: core.Actor{Kind: queueKind.String, Name: queueName.String}}
		}
		if blockAt.Valid {
			c.LastBlock = &core.EventRef{At: blockAt.String, Actor: core.Actor{Kind: blockKind.String, Name: blockName.String}, Text: blockText.String}
		}
		cards = append(cards, c)
		leases = append(leases, leaseAt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := s.waiting(ctx, q, cards); err != nil {
		return nil, err
	}
	return cards, s.expire(rules, cards, leases)
}

// waiting sets the WaitingOn of each initial or queued card, its dependencies that have
// neither merged nor passed (verifying with passedAt), and its ClosedDeps, those closed. A
// dependency closed after it passed or merged (a pass event, or an event moving it to merged) is
// done.
func (s *SQL) waiting(ctx context.Context, q querier, cards []core.Card) error {
	var want []any
	seen := map[string]bool{}
	for _, c := range cards {
		if c.Status != "initial" && c.Status != "queued" {
			continue
		}
		for _, d := range c.DependsOn {
			if !seen[d] {
				seen[d] = true
				want = append(want, d)
			}
		}
	}
	if len(want) == 0 {
		return nil
	}
	rows, err := q.QueryContext(ctx, s.q("SELECT key, status, passed_at IS NOT NULL, "+
		"EXISTS (SELECT 1 FROM activity a WHERE a.card = cards.key AND (a.kind = 'pass' OR a.to_status = 'merged')) FROM cards WHERE key IN (?"+strings.Repeat(", ?", len(want)-1)+")"), want...)
	if err != nil {
		return err
	}
	defer closeQuietly(rows)
	done, closed := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var k, status string
		var passed, wasDone bool
		if err := rows.Scan(&k, &status, &passed, &wasDone); err != nil {
			return err
		}
		done[k] = status == "merged" || status == "verifying" && passed || status == "closed" && wasDone
		closed[k] = status == "closed" && !wasDone
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range cards {
		c := &cards[i]
		if c.Status != "initial" && c.Status != "queued" {
			continue
		}
		for _, d := range c.DependsOn {
			if !done[d] {
				c.WaitingOn = append(c.WaitingOn, d)
			}
			if closed[d] {
				c.ClosedDeps = append(c.ClosedDeps, d)
			}
		}
	}
	return nil
}

// expire sets each pick's lease end from its repo's handle time and drops the
// picks whose lease has run out.
func (s *SQL) expire(rules func(repo string) (core.Rules, error), cards []core.Card, leases []sql.NullString) error {
	now := s.now().UTC()
	for i := range cards {
		c := &cards[i]
		if c.Pick == nil {
			continue
		}
		r, err := rules(c.Repo)
		if err != nil {
			return err
		}
		d := time.Duration(r.HandleTime) * time.Minute
		lease, err := time.Parse(core.TimeLayout, leases[i].String)
		if err != nil || !now.Before(lease.Add(d)) {
			c.Pick = nil
			continue
		}
		c.Pick.LeaseUntil = lease.Add(d).Format(core.TimeLayout)
	}
	return nil
}
