// Queueing and unqueueing cards.

package sqlstore

import (
	"context"
	"database/sql"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
)

func (s *SQL) QueueCard(ctx context.Context, key, text string, by core.Actor) ([]core.Card, error) {
	return s.queue(ctx, key, text, by, "initial", "queued", "queue", "Queued")
}

func (s *SQL) UnqueueCard(ctx context.Context, key, text string, by core.Actor) ([]core.Card, error) {
	return s.queue(ctx, key, text, by, "queued", "initial", "unqueue", "Unqueued")
}

// queue moves unpicked from-cards to status to: a task, bug or empty goal itself, an epic or story
// every task, bug or empty goal beneath it, in rank order, logging one kind event per moved card.
// Queuing an epic or story first orders those cards by their depends_on (see orderByDeps).
func (s *SQL) queue(ctx context.Context, key, text string, by core.Actor, from, to, kind, fallback string) ([]core.Card, error) {
	if by.Kind == "agent" {
		var err error
		if by, err = core.AgentActor(by); err != nil {
			return nil, err
		}
	}
	if err := core.CheckLength(text, "comment", core.MaxEventText); err != nil {
		return nil, err
	}
	body := strings.TrimSpace(text)
	if body == "" {
		body = fallback
	}
	out := []core.Card{}
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		if to == "queued" {
			if err := s.approved(ctx, tx, c.Repo); err != nil {
				return err
			}
		}
		var targets []core.Card
		empty, err := s.isEmptyGoal(ctx, tx, c)
		if err != nil {
			return err
		}
		if c.Type == "task" || c.Type == "bug" || empty {
			if c.Status != from {
				return core.Errorf(core.Forbidden, "cannot %s a %s card", kind, c.Status)
			}
			if c.Pick != nil {
				return core.Errorf(core.Forbidden, "%s is held by %s", key, c.Pick.Agent)
			}
			targets = []core.Card{c}
		} else {
			below, err := s.descendants(ctx, tx, c)
			if err != nil {
				return err
			}
			for _, d := range below {
				if d.Status != from || d.Pick != nil {
					continue
				}
				target := d.Type == "task" || d.Type == "bug"
				if !target {
					if target, err = s.isEmptyGoal(ctx, tx, d); err != nil {
						return err
					}
				}
				if target {
					targets = append(targets, d)
				}
			}
			if len(targets) == 0 {
				return core.Errorf(core.Invalid, "nothing to %s", kind)
			}
			if kind == "queue" {
				if targets, err = s.orderByDeps(ctx, tx, targets, c.Key, by); err != nil {
					return err
				}
			}
		}
		for _, t := range targets {
			moved, err := s.setStatus(ctx, tx, t, to, kind, body, by, dropPick)
			if err != nil {
				return err
			}
			out = append(out, moved)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// orderByDeps puts cards, given in rank order, in a stable topological order of their depends_on
// within the set: each card goes after the cards of the set it depends on, and among the cards
// ready at each step the earliest in rank goes first. Dependencies outside the set are ignored.
// The cards take over the set's own rank slots, so no other card moves, and each card whose rank
// changes logs a reorder event. A cycle within the set is Invalid and names its keys.
func (s *SQL) orderByDeps(ctx context.Context, tx *sql.Tx, cards []core.Card, queued string, by core.Actor) ([]core.Card, error) {
	order, err := core.OrderByDeps(cards)
	if err != nil {
		return nil, err
	}
	text := "Ordered by depends_on when queuing " + queued
	for i := range order {
		rank := cards[i].Rank
		if order[i].Rank == rank {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET rank = ? WHERE key = ?"), rank, order[i].Key); err != nil {
			return nil, err
		}
		if err := s.touch(ctx, tx, order[i].Key, by, "reorder", text, "", ""); err != nil {
			return nil, err
		}
		order[i].Rank = rank
	}
	return order, nil
}

// descendants returns every card beneath c at any depth, in rank order.
func (s *SQL) descendants(ctx context.Context, q querier, c core.Card) ([]core.Card, error) {
	cards, err := s.ranked(ctx, q, c.Repo)
	if err != nil {
		return nil, err
	}
	parent := make(map[string]string, len(cards))
	for _, d := range cards {
		if d.Parent != nil {
			parent[d.Key] = *d.Parent
		}
	}
	under := func(key string) bool {
		for p, ok := parent[key]; ok; p, ok = parent[p] {
			if p == c.Key {
				return true
			}
		}
		return false
	}
	out := []core.Card{}
	for _, d := range cards {
		if under(d.Key) {
			out = append(out, d)
		}
	}
	return out, nil
}
