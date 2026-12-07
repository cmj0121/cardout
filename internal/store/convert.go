package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// errDryRun rolls a dry run's conversion back once its changes are read.
var errDryRun = errors.New("dry run")

// level is a card type's depth in the hierarchy: epic 0, story 1, task and bug 2.
func level(typ string) int {
	switch typ {
	case "epic":
		return 0
	case "story":
		return 1
	}
	return 2
}

// atLevel is the card type a card shifted to level l takes: a bug stays a bug at the lowest
// level, any other card there is a task.
func atLevel(l int, typ string) string {
	switch l {
	case 0:
		return "epic"
	case 1:
		return "story"
	}
	if typ == "bug" {
		return "bug"
	}
	return "task"
}

// convertModes are the modes that fit turning a card of type from into one of type to.
func convertModes(from, to string) []string {
	switch {
	case level(to) > level(from):
		return []string{ModeDemote, ModeDetach}
	case level(to) < level(from):
		return []string{ModeWrap, ModePromote, ModeDetach}
	}
	return nil
}

// ConvertCard turns key into in.Type and reshapes the cards beneath it as in.Mode says. The
// whole conversion runs in one transaction, and a dry run rolls it back after reading what
// changed, so it reports exactly what the conversion would do.
func (s *SQL) ConvertCard(ctx context.Context, key string, in Convert, by Actor) (Conversion, error) {
	out := Conversion{Key: key, Type: in.Type, Mode: in.Mode, DryRun: in.DryRun, Changes: []CardChange{}}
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

// conversion is a planned conversion: every card's type and parent afterwards, for the card
// converted and the cards beneath it, and the card a wrap creates.
type conversion struct {
	root    Card
	in      Convert
	subtree []string        // root first, then every card beneath it, each after its parent
	cards   map[string]Card // every card of the repository, before
	typ     map[string]string
	parent  map[string]*string
	wrap    string // the type of the card a wrap creates; "" for none
}

// wrapKey stands for the card a wrap creates until it has a key.
const wrapKey = "\x00wrap"

// typeOf is key's type after the conversion.
func (v *conversion) typeOf(key string) string {
	if key == wrapKey {
		return v.wrap
	}
	if t, ok := v.typ[key]; ok {
		return t
	}
	return v.cards[key].Type
}

// convert checks and applies the conversion of key, returning its repository and every card it
// changed.
func (s *SQL) convert(ctx context.Context, tx *sql.Tx, key string, in Convert, by Actor) (string, []CardChange, error) {
	c, err := s.writable(ctx, tx, key)
	if err != nil {
		return "", nil, err
	}
	if c.Status == "merged" || c.Status == "closed" {
		return "", nil, fail(Forbidden, "cannot convert a %s card", c.Status)
	}
	if !slices.Contains(Types, in.Type) {
		return "", nil, fail(Invalid, "bad type %s", in.Type)
	}
	if in.Type == c.Type {
		return "", nil, fail(Invalid, "%s is already %s", key, article(c.Type))
	}
	before, err := s.ranked(ctx, tx, c.Repo)
	if err != nil {
		return "", nil, err
	}
	v, err := planConversion(c, in, before)
	if err != nil {
		return "", nil, err
	}
	for _, k := range v.subtree {
		if v.cards[k].Routine && v.typ[k] != "task" {
			return "", nil, fail(Invalid, "%s: a routine task must stay a task", k)
		}
		if level(v.cards[k].Type) == 2 && level(v.typ[k]) < 2 {
			if err := s.noDependents(ctx, tx, v.cards[k], "it must stay a task or bug"); err != nil {
				if e, ok := errors.AsType[*Error](err); ok {
					return "", nil, fail(e.Code, "%s: %s", k, e.Message)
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
	changes := []CardChange{}
	for _, a := range after {
		b, ok := v.cards[a.Key]
		if ok && a.Type == b.Type && equalPtr(a.Parent, b.Parent) && a.Status == b.Status {
			continue
		}
		change := CardChange{Key: a.Key, Subject: a.Subject, Created: a.Key == created,
			ToType: a.Type, ToParent: a.Parent, ToStatus: a.Status}
		if ok {
			change.FromType, change.FromParent, change.FromStatus = b.Type, b.Parent, b.Status
		}
		changes = append(changes, change)
		if !logged[a.Key] {
			text := fmt.Sprintf("Status now %s, as %s was converted to %s", a.Status, key, article(in.Type))
			if err := s.touch(ctx, tx, a.Key, by, "edit", text, "", ""); err != nil {
				return "", nil, err
			}
		}
	}
	return c.Repo, changes, nil
}

// planConversion works out every card's type and parent after converting c as in says, from
// the cards of its repository, and rejects a conversion that a card beneath c blocks, that
// in.Mode does not fit or whose result the hierarchy does not allow.
func planConversion(c Card, in Convert, cards []Card) (*conversion, error) {
	v := &conversion{root: c, in: in, cards: map[string]Card{}, typ: map[string]string{}, parent: map[string]*string{}}
	kids := map[string][]string{}
	for _, d := range cards {
		v.cards[d.Key] = d
		if d.Parent != nil {
			kids[*d.Parent] = append(kids[*d.Parent], d.Key)
		}
	}
	v.subtree = []string{c.Key}
	for i := 0; i < len(v.subtree); i++ {
		v.subtree = append(v.subtree, kids[v.subtree[i]]...)
	}
	var busy []string
	for _, k := range v.subtree {
		d := v.cards[k]
		v.typ[k], v.parent[k] = d.Type, d.Parent
		if d.Pick != nil || d.Status == "processing" || d.Status == "verifying" || d.Status == "merged" {
			busy = append(busy, k)
		}
	}
	if len(busy) > 0 {
		return nil, fail(Forbidden, "cannot convert %s while these cards are picked, processing, verifying or merged: %s",
			c.Key, strings.Join(busy, ", "))
	}
	modes := convertModes(c.Type, in.Type)
	switch {
	case in.Mode == "" && len(kids[c.Key]) > 0 && len(modes) > 0:
		return nil, fail(Invalid, "%s has cards beneath it: give a mode, one of %s", c.Key, strings.Join(modes, ", "))
	case in.Mode != "" && len(modes) == 0:
		return nil, fail(Invalid, "turning %s into %s takes no mode", article(c.Type), article(in.Type))
	case in.Mode != "" && !slices.Contains(modes, in.Mode):
		return nil, fail(Invalid, "mode %s does not fit turning %s into %s: use one of %s",
			in.Mode, article(c.Type), article(in.Type), strings.Join(modes, ", "))
	}
	v.typ[c.Key] = in.Type
	v.parent[c.Key] = v.legalAncestor(in.Type, c.Parent, c.Parent)
	switch in.Mode {
	case ModeDetach:
		for _, k := range kids[c.Key] {
			v.parent[k] = v.legalAncestor(v.cards[k].Type, c.Parent, &c.Key)
		}
	case ModeWrap:
		if len(kids[c.Key]) > 0 {
			v.wrap = atLevel(level(in.Type)+1, "")
			for _, k := range kids[c.Key] {
				v.parent[k] = new(wrapKey)
			}
		}
	case ModeDemote, ModePromote:
		shift := 1
		if in.Mode == ModePromote {
			shift = -1
		}
		for _, k := range v.subtree[1:] {
			t := v.cards[k].Type
			if l := level(t) + shift; l >= 0 && l <= 2 {
				t = atLevel(l, t)
			}
			v.typ[k] = t
			p := v.cards[k].Parent
			for placement(t, new(v.typeOf(*p))) != "" && *p != c.Key {
				p = v.parent[*p]
			}
			v.parent[k] = p
		}
	}
	return v, v.check()
}

// legalAncestor is the first of start and the cards above it that a card of type typ may sit
// beneath, nil (the top level) when there is none. A closed card qualifies only when it is
// current, the card's parent already: nothing new is filed beneath a closed card.
func (v *conversion) legalAncestor(typ string, start, current *string) *string {
	for p := start; p != nil; p = v.cards[*p].Parent {
		pc := v.cards[*p]
		if placement(typ, &pc.Type) == "" && (equalPtr(p, current) || pc.Status != "closed" || pc.Derived) {
			return p
		}
	}
	return nil
}

// check rejects a planned conversion that leaves a card it changed, or a card beneath one,
// where the hierarchy does not allow it.
func (v *conversion) check() error {
	for _, k := range v.subtree {
		d := v.cards[k]
		p := v.parent[k]
		if p == nil {
			continue
		}
		moved := v.typ[k] != d.Type || !equalPtr(p, d.Parent) || v.typeOf(*p) != v.cards[*p].Type
		if why := placement(v.typ[k], new(v.typeOf(*p))); moved && why != "" {
			return fail(Invalid, "converting %s to %s with mode %q leaves %s where it may not sit: %s",
				v.root.Key, article(v.in.Type), v.in.Mode, k, why)
		}
	}
	return nil
}

// applyConversion writes a planned conversion with an activity event on every card it changes,
// starting the goals over as moving cards beneath and away from them does, and returns the key
// of the card a wrap created ("" for none).
func (s *SQL) applyConversion(ctx context.Context, tx *sql.Tx, v *conversion, by Actor) (string, error) {
	c := v.root
	created := ""
	if v.wrap != "" {
		if err := s.cardQuota(ctx, tx, c.Repo, 1); err != nil {
			return "", err
		}
		var err error
		created, err = s.insertRow(ctx, tx, NewCard{Repo: c.Repo, Type: v.wrap, Subject: c.Subject, Summary: c.Summary, AC: c.AC, Parent: &c.Key}, by)
		if err != nil {
			return "", err
		}
		text := fmt.Sprintf("Holds the cards that were beneath %s, as it became %s", c.Key, article(v.in.Type))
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
	for _, k := range v.subtree {
		d := v.cards[k]
		typ, parent := v.typ[k], v.parent[k]
		if parent != nil && *parent == wrapKey {
			parent = &created
		}
		if typ == d.Type && equalPtr(parent, d.Parent) {
			continue
		}
		if err := s.convertOne(ctx, tx, v, d, typ, parent, by); err != nil {
			return "", err
		}
	}
	for _, k := range v.subtree {
		if v.typ[k] != v.cards[k].Type && isGoal(Card{Type: v.typ[k]}) {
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
func (s *SQL) convertOne(ctx context.Context, tx *sql.Tx, v *conversion, d Card, typ string, parent *string, by Actor) error {
	at := s.stamp()
	if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET type = ?, parent = ?, updated_at = ? WHERE key = ?"), typ, parent, at, d.Key); err != nil {
		return err
	}
	how := fmt.Sprintf(" (mode %s)", v.in.Mode)
	if v.in.Mode == "" {
		how = ""
	}
	if d.Key != v.root.Key {
		how = fmt.Sprintf(", as %s was converted to %s%s", v.root.Key, article(v.in.Type), how)
	}
	if typ != d.Type {
		text := fmt.Sprintf("Converted from %s to %s%s", article(d.Type), article(typ), how)
		if err := s.logEvent(ctx, tx, d.Key, at, by, "edit", text, "", ""); err != nil {
			return err
		}
	}
	if !equalPtr(parent, d.Parent) {
		text := "Moved to the top level" + how
		if parent != nil {
			text = "Moved beneath " + *parent + how
		}
		if err := s.logEvent(ctx, tx, d.Key, at, by, "edit", text, "", ""); err != nil {
			return err
		}
	}
	if (level(typ) == 2) != (level(d.Type) == 2) {
		var stored string
		if err := tx.QueryRowContext(ctx, s.q("SELECT status FROM cards WHERE key = ?"), d.Key).Scan(&stored); err != nil {
			return err
		}
		if stored != "closed" && stored != "initial" {
			if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET status = 'initial', passed_at = NULL, merge_checks = 0, merge_due_at = NULL, "+
				clearCause+", "+clearPick+" WHERE key = ?"), d.Key); err != nil {
				return err
			}
			text := fmt.Sprintf("Now %s: its status starts over from initial", article(typ))
			if err := s.logEvent(ctx, tx, d.Key, at, by, "edit", text, stored, "initial"); err != nil {
				return err
			}
		}
	}
	if !equalPtr(parent, d.Parent) {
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
