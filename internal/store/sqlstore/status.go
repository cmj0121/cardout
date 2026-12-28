// Moving a card between statuses and logging its events.

package sqlstore

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// clearPick drops a card's pick and its token.
const clearPick = "pick_at = NULL, pick_agent = NULL, pick_model = NULL, lease_at = NULL, pick_token_hash = NULL"

// clearCause drops a card's block cause, for a move out of blocked.
const clearCause = "block_cause = NULL"

// Extra assignments for setStatus.
const (
	dropPick   = ", " + clearPick
	resetMerge = ", passed_at = NULL, merge_checks = 0, merge_due_at = NULL"
	keepLease  = ", lease_at = ?2" // renews the holder's lease at the event time
)

// setStatus moves c to status to, applies the extra assignments and logs one event; a move to
// blocked records BlockUnknown as its cause.
func (s *SQL) setStatus(ctx context.Context, tx *sql.Tx, c core.Card, to, kind, text string, by core.Actor, extra string) (core.Card, error) {
	return s.setStatusCause(ctx, tx, c, to, core.BlockUnknown, kind, text, by, extra)
}

// setStatusCause is setStatus recording cause as the block cause when to is blocked; a move to
// any other status clears it.
func (s *SQL) setStatusCause(ctx context.Context, tx *sql.Tx, c core.Card, to, cause, kind, text string, by core.Actor, extra string) (core.Card, error) {
	card, _, err := s.moveStatus(ctx, tx, c, to, cause, kind, text, by, extra, true)
	return card, err
}

// moveStatus is setStatusCause that also returns the keys, in rank order, of the stacked cards
// a close of a card that never merged blocked, when blockStack lets it block them; never nil.
func (s *SQL) moveStatus(ctx context.Context, tx *sql.Tx, c core.Card, to, cause, kind, text string, by core.Actor, extra string,
	blockStack bool) (core.Card, []string, error) {
	at := s.stamp()
	args := []any{to, at, c.Key}
	if to == "blocked" {
		extra += ", block_cause = ?4"
		args = append(args, cause)
	} else {
		extra += ", " + clearCause
	}
	base, err := s.newVerifyBase(ctx, tx, c, to)
	if err != nil {
		return core.Card{}, nil, err
	}
	if base != nil {
		extra += ", verify_base = ?4"
		args = append(args, *base)
	}
	_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET status = ?1, updated_at = ?2"+extra+" WHERE key = ?3"), args...)
	if err != nil {
		return core.Card{}, nil, err
	}
	if err := s.logEvent(ctx, tx, c.Key, at, by, kind, text, c.Status, to); err != nil {
		return core.Card{}, nil, err
	}
	blocked := []string{}
	if to == "closed" && c.Status != "merged" && blockStack {
		if blocked, err = s.blockStacked(ctx, tx, c.Key, by); err != nil {
			return core.Card{}, nil, err
		}
	}
	card, err := s.mustFind(ctx, tx, c.Key)
	return card, blocked, err
}

// newVerifyBase returns the default-branch head ctx carries (store.WithVerifyBase) for c to take as
// its verify base on its move to status to; nil when it takes none: to is not verifying, c has one
// already, or its repository was closed or replaced since the head was read.
func (s *SQL) newVerifyBase(ctx context.Context, tx *sql.Tx, c core.Card, to string) (*string, error) {
	sha, url, ok := store.VerifyBase(ctx, c.Repo)
	if !ok || to != "verifying" || c.VerifyBase != nil {
		return nil, nil
	}
	err := s.unchanged(ctx, tx, c.Repo, url)
	if core.CodeOf(err) == core.NotApproved || errors.Is(err, store.ErrReplaced) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sha, nil
}

// blockStacked blocks the open cards stacked on base, which was closed before the board saw its
// trailer land: their branches may build on work that will not land, and only a human can say
// where they go now. It returns their keys in rank order.
func (s *SQL) blockStacked(ctx context.Context, tx *sql.Tx, base string, by core.Actor) ([]string, error) {
	cards, err := s.loadCards(ctx, tx, "stacked_on = ? AND status IN ('initial', 'queued', 'planning', 'processing', 'verifying')", base)
	if err != nil {
		return nil, err
	}
	text := fmt.Sprintf("Base %s was closed before the board saw it land on the default branch; restack this card onto the default branch or close it", base)
	keys := make([]string, 0, len(cards))
	for _, c := range cards {
		if _, err := s.setStatusCause(ctx, tx, c, "blocked", core.BlockBaseClosed, "block", text, by, dropPick); err != nil {
			return nil, err
		}
		keys = append(keys, c.Key)
	}
	return keys, nil
}

// restartStacked starts the merge checks over for the passed cards stacked on base, which has
// just merged or been closed once landed, logging text on each, and returns their keys in rank order.
func (s *SQL) restartStacked(ctx context.Context, tx *sql.Tx, base, text string, by core.Actor) ([]string, error) {
	keys, err := s.keys(ctx, tx, "stacked_on = ? AND status = 'verifying' AND passed_at IS NOT NULL", base)
	if err != nil {
		return nil, err
	}
	at := s.stamp()
	for _, key := range keys {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET updated_at = ?1, merge_checks = 0, merge_due_at = ?1 WHERE key = ?2"), at, key); err != nil {
			return nil, err
		}
		if err := s.logEvent(ctx, tx, key, at, by, "merge", text, "", ""); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

// keys returns the keys of the cards matching where, in rank order.
func (s *SQL) keys(ctx context.Context, q querier, where string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, s.q("SELECT key FROM cards WHERE ("+where+")"+hashScope(ctx, "repo")+" ORDER BY rank, id"), args...)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	keys := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// touch logs one event and sets the card's updated_at to its time.
func (s *SQL) touch(ctx context.Context, tx *sql.Tx, key string, by core.Actor, kind, text, from, to string) error {
	at := s.stamp()
	if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET updated_at = ? WHERE key = ?"), at, key); err != nil {
		return err
	}
	return s.logEvent(ctx, tx, key, at, by, kind, text, from, to)
}

func (s *SQL) logEvent(ctx context.Context, tx *sql.Tx, key, at string, by core.Actor, kind, text, from, to string) error {
	_, err := tx.ExecContext(ctx,
		s.q("INSERT INTO activity (card, at, actor_kind, actor_name, actor_member, kind, text, from_status, to_status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"),
		key, at, by.Kind, by.Name, cmp.Or(by.Member, store.TokenMember(ctx)), kind, text, core.NonEmpty(from), core.NonEmpty(to))
	if err != nil {
		return err
	}
	if kind == "queue" {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET queue_at = ?, queue_actor_kind = ?, queue_actor_name = ? WHERE key = ?"),
			at, by.Kind, by.Name, key); err != nil {
			return err
		}
	}
	if to == "blocked" {
		_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET block_at = ?, block_actor_kind = ?, block_actor_name = ?, block_text = ? WHERE key = ?"),
			at, by.Kind, by.Name, text, key)
	}
	return err
}
