// Reading cards: lists, counts, one card, its ancestors and its tree.

package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
)

// ListCards returns the cards of f.Repo that pass every filter of f, in rank order.
func (s *SQL) ListCards(ctx context.Context, f core.CardFilter) ([]core.Card, error) {
	if err := checkFilter(f); err != nil {
		return nil, err
	}
	var cards []core.Card
	err := s.read(ctx, func(q querier) error {
		if err := s.checkRepoFilter(ctx, q, f); err != nil {
			return err
		}
		var err error
		cards, err = s.ranked(ctx, q, f.Repo)
		return err
	})
	if err != nil {
		return nil, err
	}
	// touched is read from the same rows as the list, so a card and what derives from it agree
	var touched map[string]bool
	if len(f.Touched) > 0 {
		touched = core.Touched(cards, f.Touched)
	}
	keep := filterOf(f, touched)
	out := []core.Card{}
	for _, c := range cards {
		if keep(c) {
			out = append(out, c)
		}
	}
	return out, nil
}

// ListCardsPage returns a page of at most limit of the cards ListCards returns for f
// (DefaultCardPage when limit is 0 or less, MaxCardPage at most), those after cursor, the Next of
// an earlier page ("" from the first card). It reads the few columns the filters need of every
// card of the repo and the full rows of the page's cards alone. A cursor this did not write is
// Invalid; one whose card has since moved or gone continues after its rank.
func (s *SQL) ListCardsPage(ctx context.Context, f core.CardFilter, limit int, cursor string) (core.CardPage, error) {
	if err := checkFilter(f); err != nil {
		return core.CardPage{}, err
	}
	var after *core.CardCursor
	if cursor != "" {
		c, err := core.ParseCardCursor(cursor)
		if err != nil {
			return core.CardPage{}, err
		}
		after = &c
	}
	if limit <= 0 {
		limit = core.DefaultCardPage
	}
	limit = min(limit, core.MaxCardPage)
	page := core.CardPage{Cards: []core.Card{}}
	err := s.read(ctx, func(q querier) error {
		if err := s.checkRepoFilter(ctx, q, f); err != nil {
			return err
		}
		light, err := s.listRows(ctx, q, f.Repo, strings.TrimSpace(f.Query) != "")
		if err != nil {
			return err
		}
		var touched map[string]bool
		if len(f.Touched) > 0 {
			touched = core.Touched(light, f.Touched)
		}
		keep := filterOf(f, touched)
		var want []any
		var last core.Card
		for _, c := range light {
			if after != nil && !after.After(c.Rank, c.ID) || !keep(c) {
				continue
			}
			if len(want) == limit { // a card past the page: there is a next one
				page.Next = core.CardCursor{Rank: last.Rank, ID: last.ID}.Encode()
				break
			}
			want, last = append(want, c.Key), c
		}
		if len(want) == 0 {
			return nil
		}
		page.Cards, err = s.loadCards(ctx, q, "repo = ? AND key IN (?"+strings.Repeat(", ?", len(want)-1)+")", append([]any{f.Repo}, want...)...)
		return err
	})
	if err != nil {
		return core.CardPage{}, err
	}
	return page, nil
}

// checkFilter checks the filters of f that need no read.
func checkFilter(f core.CardFilter) error {
	if err := core.CheckLength(f.Query, "query", core.MaxQuery); err != nil {
		return err
	}
	if len(f.Touched) > core.MaxTouched {
		return core.Errorf(core.Invalid, "touched names %d cards, the limit is %d", len(f.Touched), core.MaxTouched)
	}
	return nil
}

// checkRepoFilter checks f's repository and then its statuses and types.
func (s *SQL) checkRepoFilter(ctx context.Context, q querier, f core.CardFilter) error {
	check := s.mustRepo
	if f.Approved {
		check = s.approved
	}
	if err := check(ctx, q, f.Repo); err != nil {
		return err
	}
	for _, v := range f.Status {
		if !slices.Contains(core.Statuses, v) {
			return core.Errorf(core.Invalid, "bad status %s", v)
		}
	}
	for _, v := range f.Type {
		if !slices.Contains(core.Types, v) {
			return core.Errorf(core.Invalid, "bad type %s", v)
		}
	}
	return nil
}

// filterOf reports whether a card passes the filters of f; touched is core.Touched of f.Touched,
// nil when it names none.
func filterOf(f core.CardFilter, touched map[string]bool) func(core.Card) bool {
	query := strings.ToLower(strings.TrimSpace(f.Query))
	return func(c core.Card) bool {
		return (touched == nil || touched[c.Key]) &&
			(len(f.Status) == 0 || slices.Contains(f.Status, c.Status)) &&
			(len(f.Type) == 0 || slices.Contains(f.Type, c.Type)) &&
			(f.Parent == "" || c.Parent != nil && *c.Parent == f.Parent) &&
			(query == "" || strings.Contains(strings.ToLower(c.Subject), query) || strings.Contains(strings.ToLower(c.Summary), query))
	}
}

// listRows returns every card of repo in rank order with only what the list filters read: its
// key, ID, rank, type, effective status (see effective), parent, stacked-on card and
// dependencies, and its subject and summary when text is set.
func (s *SQL) listRows(ctx context.Context, q querier, repo string, text bool) ([]core.Card, error) {
	cols := "key, id, rank, type, status, parent, routine, stacked_on, depends_on, '', ''"
	if text {
		cols = "key, id, rank, type, status, parent, routine, stacked_on, depends_on, subject, summary"
	}
	rows, err := q.QueryContext(ctx, s.q("SELECT "+cols+" FROM cards WHERE repo = ?"+hashScope(ctx, "repo")+" ORDER BY rank, id"), repo)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	var cards []core.Card
	var status []statusRow
	for rows.Next() {
		var c core.Card
		var deps sql.NullString
		if err := rows.Scan(&c.Key, &c.ID, &c.Rank, &c.Type, &c.Status, &c.Parent, &c.Routine, &c.StackedOn, &deps, &c.Subject, &c.Summary); err != nil {
			return nil, err
		}
		if deps.Valid {
			if err := json.Unmarshal([]byte(deps.String), &c.DependsOn); err != nil {
				return nil, fmt.Errorf("card %s depends_on: %w", c.Key, err)
			}
		}
		cards = append(cards, c)
		status = append(status, statusRow{key: c.Key, typ: c.Type, status: c.Status, parent: c.Parent, routine: c.Routine})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	effective, _ := deriveStatuses(status)
	for i := range cards {
		cards[i].Status = effective[cards[i].Key]
	}
	return cards, nil
}

func (s *SQL) Counts(ctx context.Context, repo string) (map[string]int, error) {
	var status map[string]string
	err := s.read(ctx, func(q querier) error {
		if err := s.mustRepo(ctx, q, repo); err != nil {
			return err
		}
		var err error
		status, _, err = s.effective(ctx, q, repo)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(core.Statuses))
	for _, st := range core.Statuses {
		out[st] = 0
	}
	for _, st := range status {
		out[st]++
	}
	return out, nil
}

// effective returns the status of every card in repo, an epic's or story's derived
// from its children (D4) unless it is stored as closed or it has none (an empty goal), and
// the keys of the epics and stories whose status was derived.
func (s *SQL) effective(ctx context.Context, q querier, repo string) (map[string]string, map[string]bool, error) {
	rows, err := q.QueryContext(ctx, s.q("SELECT key, type, status, parent, routine FROM cards WHERE repo = ?"), repo)
	if err != nil {
		return nil, nil, err
	}
	defer closeQuietly(rows)
	var list []statusRow
	for rows.Next() {
		var r statusRow
		if err := rows.Scan(&r.key, &r.typ, &r.status, &r.parent, &r.routine); err != nil {
			return nil, nil, err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	out, derived := deriveStatuses(list)
	return out, derived, nil
}

// statusRow is what deriveStatuses reads of a card.
type statusRow struct {
	key, typ, status string
	parent           *string
	routine          bool
}

// deriveStatuses is effective on the cards of one repo.
func deriveStatuses(list []statusRow) (map[string]string, map[string]bool) {
	type row struct {
		typ, status string
		routine     bool
	}
	cards := make(map[string]row, len(list))
	children := map[string][]string{}
	for _, r := range list {
		cards[r.key] = row{typ: r.typ, status: r.status, routine: r.routine}
		if r.parent != nil {
			children[*r.parent] = append(children[*r.parent], r.key)
		}
	}
	out := make(map[string]string, len(cards))
	derived := map[string]bool{}
	idle := map[string]bool{} // goals that are initial only because their routine tasks wait between rounds
	var status func(key string) string
	status = func(key string) string {
		if st, ok := out[key]; ok {
			return st
		}
		r := cards[key]
		st := r.status
		if (r.typ == "epic" || r.typ == "story") && st != "closed" && len(children[key]) > 0 {
			kids := make([]string, len(children[key]))
			between := true // every child has ended or waits between the rounds of a routine task
			for i, k := range children[key] {
				kids[i] = status(k)
				between = between && (kids[i] == "merged" || kids[i] == "closed" || kids[i] == "initial" && (cards[k].routine || idle[k]))
			}
			st = core.DeriveStatus(kids)
			if between && st == "queued" {
				st, idle[key] = "initial", true
			}
			st, derived[key] = core.GoalStatus(st, r.status), true
		}
		out[key] = st
		return st
	}
	for key := range cards {
		status(key)
	}
	return out, derived
}

func (s *SQL) GetCard(ctx context.Context, key string) (core.Card, error) {
	var c core.Card
	err := s.read(ctx, func(q querier) error {
		var err error
		c, err = s.fullCard(ctx, q, key)
		return err
	})
	return c, err
}

func (s *SQL) ResolveKey(ctx context.Context, key, repo string) (string, error) {
	digits, ok := core.ShortKeyID(key)
	if !ok {
		return key, nil
	}
	if repo != "" {
		return "CO-" + repo + "-" + digits, nil
	}
	id, err := strconv.ParseInt(digits, 10, 32)
	if err != nil {
		return key, nil // beyond the id column's range: no card has it, so the lookup fails as not found
	}
	var keys []string
	err = s.read(ctx, func(q querier) error {
		var err error
		keys, err = s.keys(ctx, q, "id = ?", id)
		return err
	})
	switch {
	case err != nil:
		return "", err
	case len(keys) == 1:
		return keys[0], nil
	case len(keys) > 1:
		slices.Sort(keys)
		return "", core.Errorf(core.Invalid, "%s is in several repositories (%s); pass repo or the full key", key, strings.Join(keys, ", "))
	}
	return key, nil
}

func (s *SQL) Ancestors(ctx context.Context, key string) ([]core.Card, error) {
	out := []core.Card{}
	err := s.read(ctx, func(q querier) error {
		c, err := s.mustFind(ctx, q, key)
		if err != nil {
			return err
		}
		for c.Parent != nil {
			if c, err = s.mustFind(ctx, q, *c.Parent); err != nil {
				return err
			}
			out = append(out, c)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Reverse(out)
	return out, nil
}

func (s *SQL) Tree(ctx context.Context, key string) (core.Node, error) {
	var n core.Node
	err := s.read(ctx, func(q querier) error {
		var err error
		n, err = s.tree(ctx, q, key)
		return err
	})
	return n, err
}

func (s *SQL) tree(ctx context.Context, q querier, key string) (core.Node, error) {
	root, err := s.mustFind(ctx, q, key)
	if err != nil {
		return core.Node{}, err
	}
	cards, err := s.ranked(ctx, q, root.Repo)
	if err != nil {
		return core.Node{}, err
	}
	children := make(map[string][]core.Card)
	for _, c := range cards {
		if c.Parent != nil {
			children[*c.Parent] = append(children[*c.Parent], c)
		}
	}
	var build func(core.Card) core.Node
	build = func(c core.Card) core.Node {
		n := core.Node{Card: c, Children: make([]core.Node, 0, len(children[c.Key]))}
		for _, child := range children[c.Key] {
			n.Children = append(n.Children, build(child))
		}
		return n
	}
	return build(root), nil
}
