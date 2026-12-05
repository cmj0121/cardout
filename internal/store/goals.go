package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/pressly/goose/v3"
)

// An epic or story is a goal: its status is derived from its children (D4) until they have all
// ended, and then it waits in verifying for an agent to check its own acceptance criteria. The
// outcome of that check is the goal's stored status, merged or blocked, which stands only while
// every child has ended: a child filed beneath it later reopens it (reopenGoals).
//
// An epic or story with no card beneath it at all, closed ones included, is an empty goal: its
// status is its stored one, not derived, and it is queued, picked and planned into tasks. Filing a
// card beneath it ends its planning; moving its last card away makes it an empty goal again.

// isGoal reports whether c is an epic or story.
func isGoal(c Card) bool { return c.Type == "epic" || c.Type == "story" }

// placement says why a card of type typ may not sit beneath a parent of type parentType (nil at
// the top level), or "" when it may: an epic sits only at the top level, a story beneath an epic
// or at the top level, a task or bug beneath a story or at the top level.
func placement(typ string, parentType *string) string {
	if parentType == nil {
		return ""
	}
	switch {
	case typ == "epic":
		return "an epic must be top-level, not beneath " + article(*parentType)
	case typ == "story" && *parentType != "epic":
		return "a story can sit only beneath an epic, not beneath " + article(*parentType)
	case typ != "story" && *parentType != "story":
		return fmt.Sprintf("a %s can sit only beneath a story, not beneath %s", typ, article(*parentType))
	}
	return ""
}

// article prefixes a card type with its indefinite article.
func article(typ string) string {
	if typ == "epic" {
		return "an epic"
	}
	return "a " + typ
}

// checkPlacement rejects a card of type typ beneath a parent of type parentType (nil at the top
// level) that the hierarchy does not allow.
func checkPlacement(typ string, parentType *string) error {
	if why := placement(typ, parentType); why != "" {
		return fail(Invalid, "%s", why)
	}
	return nil
}

// checkHierarchy rejects an edit that moves c beneath another parent or changes its type into a
// place the hierarchy does not allow; typed says its type changed, so its children are checked
// beneath the new type too. Other edits are not checked, so a card filed before the rule stays
// editable.
func (s *SQL) checkHierarchy(ctx context.Context, q querier, c Card, typed bool) error {
	if c.Parent != nil {
		p, err := s.mustFind(ctx, q, *c.Parent)
		if err != nil {
			return err
		}
		if err := checkPlacement(c.Type, &p.Type); err != nil {
			return err
		}
	}
	if !typed {
		return nil
	}
	rows, err := q.QueryContext(ctx, s.q("SELECT DISTINCT type FROM cards WHERE parent = ? ORDER BY type"), c.Key)
	if err != nil {
		return err
	}
	defer closeQuietly(rows)
	for rows.Next() {
		var child string
		if err := rows.Scan(&child); err != nil {
			return err
		}
		if why := placement(child, &c.Type); why != "" {
			return fail(Invalid, "%s has a %s beneath it: %s", c.Key, child, why)
		}
	}
	return rows.Err()
}

// emptyGoal is the condition on cards of an epic or story with no card beneath it, closed ones
// included. Migration 29 copies it to reset the empty goals that were not closed.
const emptyGoal = "type IN ('epic', 'story') AND NOT EXISTS (SELECT 1 FROM cards AS c WHERE c.parent = cards.key)"

// isEmptyGoal reports whether c is an empty goal, whose status is its stored one.
func (s *SQL) isEmptyGoal(ctx context.Context, q querier, c Card) (bool, error) {
	if !isGoal(c) {
		return false, nil
	}
	var n int
	err := q.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM cards WHERE key = ? AND "+emptyGoal), c.Key).Scan(&n)
	return n > 0, err
}

// resetEmptyGoals stores initial, without a pick or a pass, on the empty goals matching where
// that are not closed, as migration 29 did, and returns how many it reset.
func (s *SQL) resetEmptyGoals(ctx context.Context, tx *sql.Tx, where string, args ...any) (int64, error) {
	res, err := tx.ExecContext(ctx, s.q("UPDATE cards SET status = 'initial', passed_at = NULL, "+clearCause+", "+clearPick+" WHERE ("+where+") AND status <> 'closed' AND "+emptyGoal), args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// emptied resets goal to initial without a pick, unless it is closed, once it has just become
// an empty goal, and logs text: its stored status shows from now on.
func (s *SQL) emptied(ctx context.Context, tx *sql.Tx, goal, text string, by Actor) error {
	if n, err := s.resetEmptyGoals(ctx, tx, "key = ?", goal); err != nil || n == 0 {
		return err
	}
	return s.touch(ctx, tx, goal, by, "edit", text, "", "")
}

// goalStatus is an epic's or story's status from its children's derived status and its own
// stored one: a stored merged or blocked outcome of a goal verification replaces verifying.
func goalStatus(derived, stored string) string {
	if derived == "verifying" && (stored == "merged" || stored == "blocked") {
		return stored
	}
	return derived
}

// reopenGoals starts the goal verification over for parent and every epic or story above it,
// as a card key was just filed or moved beneath them: a stored merged or blocked outcome goes
// back to initial, so the goal derives its status from its children again, and a verifier's
// pick on it is dropped. A parent that was an empty goal, key its first card, likewise goes back
// to initial from queued, planning or blocked: its planning ends and its pick is dropped.
func (s *SQL) reopenGoals(ctx context.Context, tx *sql.Tx, parent *string, key string, by Actor) error {
	seen := map[string]bool{}
	for p := parent; p != nil && !seen[*p]; {
		seen[*p] = true
		var typ, status string
		var next sql.NullString
		if err := tx.QueryRowContext(ctx, s.q("SELECT type, status, parent FROM cards WHERE key = ?"), *p).Scan(&typ, &status, &next); err != nil {
			return err
		}
		planned := false
		if p == parent && (status == "queued" || status == "planning" || status == "blocked") {
			var others int
			if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM cards WHERE parent = ? AND key <> ?"), *p, key).Scan(&others); err != nil {
				return err
			}
			planned = others == 0
		}
		if typ == "epic" || typ == "story" {
			if planned {
				at := s.stamp()
				if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET status = 'initial', updated_at = ?, "+clearCause+", "+clearPick+" WHERE key = ?"), at, *p); err != nil {
					return err
				}
				text := fmt.Sprintf("Planned: %s was filed beneath it; its status now follows its cards", key)
				if err := s.logEvent(ctx, tx, *p, at, by, "edit", text, "", ""); err != nil {
					return err
				}
			} else if status == "merged" || status == "blocked" {
				at := s.stamp()
				if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET status = 'initial', updated_at = ?, passed_at = NULL, "+clearCause+", "+clearPick+" WHERE key = ?"), at, *p); err != nil {
					return err
				}
				text := fmt.Sprintf("Goal verification starts over: %s was filed beneath it", key)
				if err := s.logEvent(ctx, tx, *p, at, by, "edit", text, "", ""); err != nil {
					return err
				}
			} else if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET "+clearPick+" WHERE key = ? AND pick_at IS NOT NULL"), *p); err != nil {
				return err
			}
		}
		if !next.Valid {
			break
		}
		p = &next.String
	}
	return nil
}

// legacyDerive is derive before goal verification: merged once every child ended and one merged.
func legacyDerive(children []string) string {
	st := derive(children)
	if st == "verifying" {
		return "merged"
	}
	return st
}

// keepLegacyMerged stores merged for every epic or story (of repo, or every repository when
// repo is "") whose status was derived merged before goal verification, so an upgrade or an
// import of an older board leaves it merged instead of sending it to verifying.
func keepLegacyMerged(ctx context.Context, tx *sql.Tx, rebind func(string) string, repo string) error {
	query, args := "SELECT key, type, status, parent FROM cards", []any{}
	if repo != "" {
		query, args = query+" WHERE repo = ?", append(args, repo)
	}
	rows, err := tx.QueryContext(ctx, rebind(query), args...)
	if err != nil {
		return err
	}
	type row struct{ typ, status string }
	cards := map[string]row{}
	children := map[string][]string{}
	for rows.Next() {
		var key string
		var r row
		var parent sql.NullString
		if err := rows.Scan(&key, &r.typ, &r.status, &parent); err != nil {
			closeQuietly(rows)
			return err
		}
		cards[key] = r
		if parent.Valid {
			children[parent.String] = append(children[parent.String], key)
		}
	}
	if err := rows.Err(); err != nil {
		closeQuietly(rows)
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	out := map[string]string{}
	var status func(key string) string
	status = func(key string) string {
		if st, ok := out[key]; ok {
			return st
		}
		r := cards[key]
		st := r.status
		if (r.typ == "epic" || r.typ == "story") && st != "closed" {
			kids := make([]string, len(children[key]))
			for i, k := range children[key] {
				kids[i] = status(k)
			}
			st = legacyDerive(kids)
		}
		out[key] = st
		return st
	}
	for key, r := range cards {
		if (r.typ != "epic" && r.typ != "story") || r.status == "closed" || status(key) != "merged" {
			continue
		}
		if _, err := tx.ExecContext(ctx, rebind("UPDATE cards SET status = 'merged' WHERE key = ?"), key); err != nil {
			return err
		}
	}
	return nil
}

// goalsVersion is the migration that keeps the epics and stories already merged merged.
const goalsVersion = 22

// goalsMigration is migration 22 for dialect d: its up keeps the legacy merged epics and stories
// merged; its down drops every stored goal verification outcome, which older binaries ignore.
func goalsMigration(d dialect) *goose.Migration {
	return goose.NewGoMigration(goalsVersion,
		&goose.GoFunc{RunTx: func(ctx context.Context, tx *sql.Tx) error {
			return keepLegacyMerged(ctx, tx, d.rebind, "")
		}},
		&goose.GoFunc{RunTx: func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "UPDATE cards SET status = 'initial' WHERE type IN ('epic', 'story') AND status IN ('merged', 'blocked')")
			return err
		}})
}

// unblockGoal moves a blocked epic or story to verifying, for its goal to be verified again, or
// to merged, a human accepting it as it is; the result is stored in *card. A blocked empty goal
// moves to queued, for its planning to go on, or to initial, to be queued later; unblocking it to
// queued also logs a queue event by the human, which the planning agent reads as the go-ahead.
func (s *SQL) unblockGoal(ctx context.Context, tx *sql.Tx, c Card, to, text string, by Actor, card *Card) error {
	empty, err := s.isEmptyGoal(ctx, tx, c)
	if err != nil {
		return err
	}
	stored := map[string]string{"verifying": "initial", "merged": "merged"}[to]
	if empty {
		stored = map[string]string{"queued": "queued", "initial": "initial"}[to]
		if stored == "" {
			return fail(Invalid, "an empty epic or story unblocks only to queued or initial, not %s", to)
		}
	} else if stored == "" {
		return fail(Invalid, "an epic or story unblocks only to verifying or merged, not %s", to)
	}
	reason, err := requireText(text, "reason", MaxEventText)
	if err != nil {
		return err
	}
	at := s.stamp()
	if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET status = ?, updated_at = ?, "+clearCause+", "+clearPick+" WHERE key = ?"), stored, at, c.Key); err != nil {
		return err
	}
	if err := s.logEvent(ctx, tx, c.Key, at, by, "status", reason, c.Status, to); err != nil {
		return err
	}
	if empty && to == "queued" {
		if err := s.logEvent(ctx, tx, c.Key, at, by, "queue", "Queued", "", ""); err != nil {
			return err
		}
	}
	*card, err = s.mustFind(ctx, tx, c.Key)
	return err
}
