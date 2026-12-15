// Reordering a repository's cards, and the sparse ranks that keep a move to one row.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"

	"github.com/cmj0121/cardout/internal/core"
)

// rankGap is the distance between the ranks of two cards placed next to each other at an end
// of a repository, and between every two after a respace: a move takes the midpoint of its
// neighbours, so a gap takes 16 moves into the same place before it is exhausted.
const rankGap = 1 << 16

func (s *SQL) MoveCard(ctx context.Context, key string, t core.Target, by core.Actor) (core.Moved, error) {
	var out core.Moved
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		out = core.Moved{}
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
		if out.Respaced, err = s.place(ctx, tx, c, anchor, where == "after"); err != nil {
			return err
		}
		if err := s.touch(ctx, tx, key, by, "reorder", "Moved "+where+" "+anchorKey, "", ""); err != nil {
			return err
		}
		out.Cards, err = s.ranked(ctx, tx, c.Repo)
		return err
	})
	return out, err
}

// place ranks c right before or after anchor, a card of its repository, writing c's row alone
// unless the gap there is exhausted: then it respaces the whole repository and reports true.
func (s *SQL) place(ctx context.Context, tx *sql.Tx, c, anchor core.Card, after bool) (bool, error) {
	rank, ok, err := s.rankBeside(ctx, tx, c, anchor, after)
	if err != nil {
		return false, err
	}
	if !ok {
		return true, s.respace(ctx, tx, c.Repo, c.Key, anchor.Key, after)
	}
	if rank == c.Rank {
		return false, nil
	}
	_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET rank = ? WHERE key = ?"), rank, c.Key)
	return false, err
}

// rankBeside returns a rank that puts c right before or after anchor in (rank, id) order, and
// false when no integer is left between anchor and its neighbour on that side. c itself never
// counts as the neighbour, and it keeps its rank when that already lies in the gap, so moving
// a card to where it is uses the gap up no further.
func (s *SQL) rankBeside(ctx context.Context, q querier, c, anchor core.Card, after bool) (int64, bool, error) {
	query := "SELECT rank FROM cards WHERE repo = ? AND key <> ? AND (rank < ? OR (rank = ? AND id < ?)) ORDER BY rank DESC, id DESC LIMIT 1"
	if after {
		query = "SELECT rank FROM cards WHERE repo = ? AND key <> ? AND (rank > ? OR (rank = ? AND id > ?)) ORDER BY rank, id LIMIT 1"
	}
	var next sql.NullInt64
	err := q.QueryRowContext(ctx, s.q(query), anchor.Repo, c.Key, anchor.Rank, anchor.Rank, anchor.ID).Scan(&next)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	lo, hi, hasLo, hasHi := next.Int64, anchor.Rank, next.Valid, true
	if after {
		lo, hi, hasLo, hasHi = anchor.Rank, next.Int64, true, next.Valid
	}
	if (!hasLo || c.Rank > lo) && (!hasHi || c.Rank < hi) {
		return c.Rank, true, nil
	}
	// a rank past either end of int64 would wrap around: respace instead
	switch {
	case !hasLo && hi >= math.MinInt64+rankGap:
		return hi - rankGap, true, nil
	case !hasHi && lo <= math.MaxInt64-rankGap:
		return lo + rankGap, true, nil
	case hasLo && hasHi:
		// lo < hi, so their distance fits a uint64 even when hi-lo overflows an int64
		if gap := uint64(hi) - uint64(lo); gap >= 2 {
			return lo + int64(gap/2), true, nil
		}
	}
	return 0, false, nil
}

// respace gives every card of repo a rank rankGap apart, in their order with key moved right
// before or after anchor.
func (s *SQL) respace(ctx context.Context, tx *sql.Tx, repo, key, anchor string, after bool) error {
	order, err := s.rankedKeys(ctx, tx, repo)
	if err != nil {
		return err
	}
	order = slices.DeleteFunc(order, func(k string) bool { return k == key })
	at := slices.Index(order, anchor)
	if after {
		at++
	}
	for i, k := range slices.Insert(order, at, key) {
		rank := int64(i) * rankGap
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET rank = ? WHERE key = ? AND rank <> ?"), rank, k, rank); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQL) rankedKeys(ctx context.Context, q querier, repo string) ([]string, error) {
	return s.keys(ctx, q, "repo = ?", repo)
}

// endRank returns the rank that puts a new card of repo at its top or, by default, its bottom:
// rankGap past the end, and 0 in an empty repository. No other row is written. Past an end of
// int64 the rank saturates there: the new card ties the end card, and their ids order the two.
func (s *SQL) endRank(ctx context.Context, q querier, repo string, top bool) (int64, error) {
	var lo, hi sql.NullInt64
	if err := q.QueryRowContext(ctx, s.q("SELECT MIN(rank), MAX(rank) FROM cards WHERE repo = ?"), repo).Scan(&lo, &hi); err != nil {
		return 0, err
	}
	switch {
	case !lo.Valid:
		return 0, nil
	case top:
		return max(lo.Int64, math.MinInt64+rankGap) - rankGap, nil
	}
	return min(hi.Int64, math.MaxInt64-rankGap) + rankGap, nil
}
