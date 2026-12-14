// A card's links: its branch and pull request, the card it is stacked on and the ones it waits on.

package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
)

func (s *SQL) LinkCard(ctx context.Context, key string, branch, pr *string, by core.Actor) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		if branch == nil && pr == nil {
			return core.Errorf(core.Invalid, "branch or pr is required")
		}
		b, err := core.CheckLink(branch, core.CheckBranch)
		if err != nil {
			return err
		}
		p, err := core.CheckLink(pr, core.CheckPR)
		if err != nil {
			return err
		}
		var parts []string
		if b != nil {
			parts = append(parts, linkText("Branch", b))
		} else {
			b = c.Branch
		}
		if p != nil {
			parts = append(parts, linkText("Pull request", p))
		} else {
			p = c.PR
		}
		if err := s.touch(ctx, tx, key, by, "link", strings.Join(parts, "; "), "", ""); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET branch = ?, pr = ?, lease_at = updated_at WHERE key = ?"), b, p, key)
		return err
	})
}

func (s *SQL) StackCard(ctx context.Context, key string, base *string, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, held, err := s.actorWritable(ctx, tx, key, by)
		if err != nil {
			return err
		}
		by = held
		if c.Type != "task" && c.Type != "bug" {
			return core.Errorf(core.Invalid, "only a task or bug can be stacked")
		}
		if c.Status == "merged" || c.Status == "closed" {
			return core.Errorf(core.Forbidden, "cannot stack a %s card", c.Status)
		}
		var b *string
		if base != nil && strings.TrimSpace(*base) != "" {
			k := strings.ToUpper(strings.TrimSpace(*base))
			if err := s.checkStack(ctx, tx, c, k); err != nil {
				return err
			}
			b = &k
		}
		if core.EqualPtr(b, c.StackedOn) {
			card, err = s.fullCard(ctx, tx, key)
			return err
		}
		text := "Stack cleared"
		if b != nil {
			text = "Stacked on " + *b
		}
		if err := s.touch(ctx, tx, key, by, "link", text, "", ""); err != nil {
			return err
		}
		renew := leaseRenew(by)
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET stacked_on = ?"+renew+" WHERE key = ?"), b, key); err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

// checkStack rejects a base that is c itself, missing, in another repo, not a task or bug,
// closed, or stacked (through any chain) on c.
func (s *SQL) checkStack(ctx context.Context, q querier, c core.Card, base string) error {
	if base == c.Key {
		return core.Errorf(core.Invalid, "a card cannot be stacked on itself")
	}
	b, err := s.mustFind(ctx, q, base)
	if err != nil {
		return err
	}
	if b.Repo != c.Repo {
		return core.Errorf(core.CrossRepo, "base must be in the same repository")
	}
	if b.Type != "task" && b.Type != "bug" {
		return core.Errorf(core.Invalid, "base %s is not a task or bug", base)
	}
	if b.Status == "closed" {
		return core.Errorf(core.Invalid, "base %s is closed", base)
	}
	if b.Routine {
		return core.Errorf(core.Invalid, "base %s is a routine task, which never stays merged", base)
	}
	for seen := map[string]bool{b.Key: true}; b.StackedOn != nil; seen[b.Key] = true {
		if *b.StackedOn == c.Key || seen[*b.StackedOn] {
			return core.Errorf(core.Invalid, "stacking on %s would create a cycle", base)
		}
		if b, err = s.mustFind(ctx, q, *b.StackedOn); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQL) DependCard(ctx context.Context, key string, deps []string, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, held, err := s.actorWritable(ctx, tx, key, by)
		if err != nil {
			return err
		}
		by = held
		if c.Status == "merged" || c.Status == "closed" {
			return core.Errorf(core.Forbidden, "cannot change the dependencies of a %s card", c.Status)
		}
		d, err := s.checkDeps(ctx, tx, c, deps)
		if err != nil {
			return err
		}
		if slices.Equal(d, c.DependsOn) {
			card, err = s.fullCard(ctx, tx, key)
			return err
		}
		if err := s.touch(ctx, tx, key, by, "link", dependsText(d), "", ""); err != nil {
			return err
		}
		renew := leaseRenew(by)
		j, err := depsJSON(d)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET depends_on = ?"+renew+" WHERE key = ?"), j, key); err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

// checkDeps normalises deps (trimmed, upper-cased, blanks and repeats dropped, in order) for
// card c, which has no key yet when it is new. c must be a task or bug, and each dependency
// another task or bug of c's repository that is not closed, with no chain leading back to c.
func (s *SQL) checkDeps(ctx context.Context, q querier, c core.Card, deps []string) ([]string, error) {
	out := []string{}
	for _, d := range deps {
		k := strings.ToUpper(strings.TrimSpace(d))
		if k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	if c.Type != "task" && c.Type != "bug" {
		return nil, core.Errorf(core.Invalid, "only a task or bug can depend on other cards")
	}
	if len(out) > core.MaxDepends {
		return nil, core.Errorf(core.Invalid, "a card may depend on at most %d cards", core.MaxDepends)
	}
	for _, k := range out {
		if k == c.Key {
			return nil, core.Errorf(core.Invalid, "a card cannot depend on itself")
		}
		d, err := s.mustFind(ctx, q, k)
		if err != nil {
			return nil, err
		}
		if d.Repo != c.Repo {
			return nil, core.Errorf(core.CrossRepo, "dependency %s must be in the same repository", k)
		}
		if d.Type != "task" && d.Type != "bug" {
			return nil, core.Errorf(core.Invalid, "dependency %s is not a task or bug", k)
		}
		if d.Status == "closed" {
			return nil, core.Errorf(core.Invalid, "dependency %s is closed", k)
		}
		if d.Routine {
			return nil, core.Errorf(core.Invalid, "dependency %s is a routine task, which never stays done", k)
		}
	}
	if c.Key == "" {
		return out, nil
	}
	seen := map[string]bool{}
	todo := slices.Clone(out)
	for len(todo) > 0 {
		k := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if k == c.Key {
			return nil, core.Errorf(core.Invalid, "depending on %s would create a cycle", strings.Join(out, ", "))
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		d, err := s.mustFind(ctx, q, k)
		if err != nil {
			return nil, err
		}
		todo = append(todo, d.DependsOn...)
	}
	return out, nil
}

// noDependents rejects turning c into an epic or story, or a routine task, while it has
// dependencies or other cards depend on it; then says what may not change.
func (s *SQL) noDependents(ctx context.Context, q querier, c core.Card, then string) error {
	if len(c.DependsOn) > 0 {
		return core.Errorf(core.Invalid, "a card with dependencies must stay a task or bug")
	}
	keys, err := s.keys(ctx, q, "repo = ? AND depends_on LIKE ?", c.Repo, `%"`+c.Key+`"%`)
	if err != nil {
		return err
	}
	if len(keys) > 0 {
		return core.Errorf(core.Invalid, "%s depends on this card, so %s", strings.Join(keys, ", "), then)
	}
	return nil
}

// depsJSON is the stored form of deps: NULL when there are none.
func depsJSON(deps []string) (*string, error) {
	if len(deps) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(deps)
	if err != nil {
		return nil, err
	}
	return new(string(b)), nil
}

// dependsText is the event text of setting a card's dependencies to deps.
func dependsText(deps []string) string {
	if len(deps) == 0 {
		return "Dependencies cleared"
	}
	return "Depends on " + strings.Join(deps, ", ")
}
