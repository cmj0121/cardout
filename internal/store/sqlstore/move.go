// Reordering a repository's cards.

package sqlstore

import (
	"context"
	"database/sql"
	"slices"

	"github.com/cmj0121/cardout/internal/core"
)

func (s *SQL) MoveCard(ctx context.Context, key string, t core.Target, by core.Actor) ([]core.Card, error) {
	var out []core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		if (t.Before == "") == (t.After == "") {
			return core.Errorf(core.Invalid, "give exactly one of before or after")
		}
		anchorKey, where := t.Before, "before"
		if t.After != "" {
			anchorKey, where = t.After, "after"
		}
		if anchorKey == key {
			return core.Errorf(core.Invalid, "cannot move a card onto itself")
		}
		anchor, err := s.mustFind(ctx, tx, anchorKey)
		if err != nil {
			return err
		}
		if anchor.Repo != c.Repo {
			return core.Errorf(core.CrossRepo, "cards are in different repositories")
		}
		order, err := s.rankedKeys(ctx, tx, c.Repo)
		if err != nil {
			return err
		}
		order = slices.DeleteFunc(order, func(k string) bool { return k == key })
		at := slices.Index(order, anchorKey)
		if where == "after" {
			at++
		}
		order = slices.Insert(order, at, key)
		if err := s.renumber(ctx, tx, order); err != nil {
			return err
		}
		if err := s.touch(ctx, tx, key, by, "reorder", "Moved "+where+" "+anchorKey, "", ""); err != nil {
			return err
		}
		out, err = s.ranked(ctx, tx, c.Repo)
		return err
	})
	return out, err
}

func (s *SQL) rankedKeys(ctx context.Context, q querier, repo string) ([]string, error) {
	return s.keys(ctx, q, "repo = ?", repo)
}

func (s *SQL) renumber(ctx context.Context, tx *sql.Tx, order []string) error {
	for i, k := range order {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET rank = ? WHERE key = ? AND rank <> ?"), i, k, i); err != nil {
			return err
		}
	}
	return nil
}
