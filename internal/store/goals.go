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

// isGoal reports whether c is an epic or story.
func isGoal(c Card) bool { return c.Type == "epic" || c.Type == "story" }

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
// pick on it is dropped.
func (s *SQL) reopenGoals(ctx context.Context, tx *sql.Tx, parent *string, key string, by Actor) error {
	seen := map[string]bool{}
	for p := parent; p != nil && !seen[*p]; {
		seen[*p] = true
		var typ, status string
		var next sql.NullString
		if err := tx.QueryRowContext(ctx, s.q("SELECT type, status, parent FROM cards WHERE key = ?"), *p).Scan(&typ, &status, &next); err != nil {
			return err
		}
		if typ == "epic" || typ == "story" {
			if status == "merged" || status == "blocked" {
				at := s.stamp()
				if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET status = 'initial', updated_at = ?, passed_at = NULL, "+clearPick+" WHERE key = ?"), at, *p); err != nil {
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
// to merged, a human accepting it as it is; the result is stored in *card.
func (s *SQL) unblockGoal(ctx context.Context, tx *sql.Tx, c Card, to, text string, by Actor, card *Card) error {
	stored := map[string]string{"verifying": "initial", "merged": "merged"}[to]
	if stored == "" {
		return fail(Invalid, "an epic or story unblocks only to verifying or merged, not %s", to)
	}
	reason, err := requireText(text, "reason", MaxEventText)
	if err != nil {
		return err
	}
	at := s.stamp()
	if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET status = ?, updated_at = ?, "+clearPick+" WHERE key = ?"), stored, at, c.Key); err != nil {
		return err
	}
	if err := s.logEvent(ctx, tx, c.Key, at, by, "status", reason, c.Status, to); err != nil {
		return err
	}
	*card, err = s.mustFind(ctx, tx, c.Key)
	return err
}
