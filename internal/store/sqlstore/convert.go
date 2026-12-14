// Changing a card's type and reshaping the cards beneath it.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/cmj0121/cardout/internal/core"
)

// errDryRun rolls a dry run's conversion back once its changes are read.
var errDryRun = errors.New("dry run")

// ConvertCard turns key into in.Type and reshapes the cards beneath it as in.Mode says. The
// whole conversion runs in one transaction, and a dry run rolls it back after reading what
// changed, so it reports exactly what the conversion would do.
func (s *SQL) ConvertCard(ctx context.Context, key string, in core.Convert, by core.Actor) (core.Conversion, error) {
	out := core.Conversion{Key: key, Type: in.Type, Mode: in.Mode, DryRun: in.DryRun, Changes: []core.CardChange{}}
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		repo, changes, err := s.convert(ctx, tx, key, in, by)
		if err != nil {
			return err
		}
		out.Repo, out.Changes = repo, changes
		if in.DryRun {
			return errDryRun
		}
		return nil
	})
	if errors.Is(err, errDryRun) {
		err = nil
	}
	return out, err
}

// convert checks and applies the conversion of key, returning its repository and every card it
// changed.
func (s *SQL) convert(ctx context.Context, tx *sql.Tx, key string, in core.Convert, by core.Actor) (string, []core.CardChange, error) {
	c, err := s.writable(ctx, tx, key)
	if err != nil {
		return "", nil, err
	}
	if c.Status == "merged" || c.Status == "closed" {
		return "", nil, core.Errorf(core.Forbidden, "cannot convert a %s card", c.Status)
	}
	if !slices.Contains(core.Types, in.Type) {
		return "", nil, core.Errorf(core.Invalid, "bad type %s", in.Type)
	}
	if in.Type == c.Type {
		return "", nil, core.Errorf(core.Invalid, "%s is already %s", key, core.Article(c.Type))
	}
	before, err := s.ranked(ctx, tx, c.Repo)
	if err != nil {
		return "", nil, err
	}
	v, err := core.PlanConversion(c, in, before)
	if err != nil {
		return "", nil, err
	}
	for _, k := range v.Subtree {
		if v.Cards[k].Routine && v.Types[k] != "task" {
			return "", nil, core.Errorf(core.Invalid, "%s: a routine task must stay a task", k)
		}
		if core.Level(v.Cards[k].Type) == 2 && core.Level(v.Types[k]) < 2 {
			if err := s.noDependents(ctx, tx, v.Cards[k], "it must stay a task or bug"); err != nil {
				if e, ok := errors.AsType[*core.Error](err); ok {
					return "", nil, core.Errorf(e.Code, "%s: %s", k, e.Message)
				}
				return "", nil, err
			}
		}
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq), 0) FROM activity").Scan(&seq); err != nil {
		return "", nil, err
	}
	created, err := s.applyConversion(ctx, tx, v, by)
	if err != nil {
		return "", nil, err
	}
	after, err := s.ranked(ctx, tx, c.Repo)
	if err != nil {
		return "", nil, err
	}
	logged, err := s.loggedSince(ctx, tx, seq)
	if err != nil {
		return "", nil, err
	}
	changes := []core.CardChange{}
	for _, a := range after {
		b, ok := v.Cards[a.Key]
		if ok && a.Type == b.Type && core.EqualPtr(a.Parent, b.Parent) && a.Status == b.Status {
			continue
		}
		change := core.CardChange{Key: a.Key, Subject: a.Subject, Created: a.Key == created,
			ToType: a.Type, ToParent: a.Parent, ToStatus: a.Status}
		if ok {
			change.FromType, change.FromParent, change.FromStatus = b.Type, b.Parent, b.Status
		}
		changes = append(changes, change)
		if !logged[a.Key] {
			text := fmt.Sprintf("Status now %s, as %s was converted to %s", a.Status, key, core.Article(in.Type))
			if err := s.touch(ctx, tx, a.Key, by, "edit", text, "", ""); err != nil {
				return "", nil, err
			}
		}
	}
	return c.Repo, changes, nil
}

// applyConversion writes a planned conversion with an activity event on every card it changes,
// starting the goals over as moving cards beneath and away from them does, and returns the key
// of the card a wrap created ("" for none).
func (s *SQL) applyConversion(ctx context.Context, tx *sql.Tx, v *core.ConversionPlan, by core.Actor) (string, error) {
	c := v.Root
	created := ""
	if v.Wrap != "" {
		if err := s.cardQuota(ctx, tx, c.Repo, 1); err != nil {
			return "", err
		}
		var err error
		created, err = s.insertRow(ctx, tx, core.NewCard{Repo: c.Repo, Type: v.Wrap, Subject: c.Subject, Summary: c.Summary, AC: c.AC, Parent: &c.Key}, by)
		if err != nil {
			return "", err
		}
		text := fmt.Sprintf("Holds the cards that were beneath %s, as it became %s", c.Key, core.Article(v.In.Type))
		if err := s.touch(ctx, tx, created, by, "edit", text, "", ""); err != nil {
			return "", err
		}
		order, err := s.rankedKeys(ctx, tx, c.Repo)
		if err != nil {
			return "", err
		}
		order = slices.DeleteFunc(order, func(k string) bool { return k == created })
		order = slices.Insert(order, slices.Index(order, c.Key)+1, created)
		if err := s.renumber(ctx, tx, order); err != nil {
			return "", err
		}
	}
	for _, k := range v.Subtree {
		d := v.Cards[k]
		typ, parent := v.Types[k], v.Parents[k]
		if parent != nil && *parent == core.WrapKey {
			parent = &created
		}
		if typ == d.Type && core.EqualPtr(parent, d.Parent) {
			continue
		}
		if err := s.convertOne(ctx, tx, v, d, typ, parent, by); err != nil {
			return "", err
		}
	}
	for _, k := range v.Subtree {
		if v.Types[k] != v.Cards[k].Type && core.IsGoal(core.Card{Type: v.Types[k]}) {
			if err := s.emptied(ctx, tx, k, "Now an empty goal: its status starts over from initial", by); err != nil {
				return "", err
			}
		}
	}
	return created, nil
}

// convertOne gives card d of conversion v its new type and parent and logs each change. A card
// that changes between a task or bug and an epic or story starts over from initial, unless it
// is closed: its old status means nothing at its new level.
func (s *SQL) convertOne(ctx context.Context, tx *sql.Tx, v *core.ConversionPlan, d core.Card, typ string, parent *string, by core.Actor) error {
	at := s.stamp()
	if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET type = ?, parent = ?, updated_at = ? WHERE key = ?"), typ, parent, at, d.Key); err != nil {
		return err
	}
	how := fmt.Sprintf(" (mode %s)", v.In.Mode)
	if v.In.Mode == "" {
		how = ""
	}
	if d.Key != v.Root.Key {
		how = fmt.Sprintf(", as %s was converted to %s%s", v.Root.Key, core.Article(v.In.Type), how)
	}
	if typ != d.Type {
		text := fmt.Sprintf("Converted from %s to %s%s", core.Article(d.Type), core.Article(typ), how)
		if err := s.logEvent(ctx, tx, d.Key, at, by, "edit", text, "", ""); err != nil {
			return err
		}
	}
	if !core.EqualPtr(parent, d.Parent) {
		text := "Moved to the top level" + how
		if parent != nil {
			text = "Moved beneath " + *parent + how
		}
		if err := s.logEvent(ctx, tx, d.Key, at, by, "edit", text, "", ""); err != nil {
			return err
		}
	}
	if (core.Level(typ) == 2) != (core.Level(d.Type) == 2) {
		var stored string
		if err := tx.QueryRowContext(ctx, s.q("SELECT status FROM cards WHERE key = ?"), d.Key).Scan(&stored); err != nil {
			return err
		}
		if stored != "closed" && stored != "initial" {
			if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET status = 'initial', passed_at = NULL, merge_checks = 0, merge_due_at = NULL, "+
				clearCause+", "+clearPick+" WHERE key = ?"), d.Key); err != nil {
				return err
			}
			text := fmt.Sprintf("Now %s: its status starts over from initial", core.Article(typ))
			if err := s.logEvent(ctx, tx, d.Key, at, by, "edit", text, stored, "initial"); err != nil {
				return err
			}
		}
	}
	if !core.EqualPtr(parent, d.Parent) {
		if err := s.reopenGoals(ctx, tx, parent, d.Key, by); err != nil {
			return err
		}
		if d.Parent != nil {
			text := fmt.Sprintf("%s, its last card, was moved away: it is an empty goal again", d.Key)
			if err := s.emptied(ctx, tx, *d.Parent, text, by); err != nil {
				return err
			}
		}
	}
	return nil
}

// loggedSince is the set of cards with an activity event after seq.
func (s *SQL) loggedSince(ctx context.Context, tx *sql.Tx, seq int64) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, s.q("SELECT DISTINCT card FROM activity WHERE seq > ?"), seq)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}
