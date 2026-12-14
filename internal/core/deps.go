// Ordering cards by their dependencies and naming a cycle among them.

package core

import (
	"slices"
	"strings"
)

// OrderByDeps is cards, given in rank order, in a stable topological order of their depends_on
// within the set: each card after the cards of the set it depends on, the earliest in rank
// first among those ready at each step. A cycle within the set is Invalid and names its keys.
func OrderByDeps(cards []Card) ([]Card, error) {
	in := make(map[string]bool, len(cards))
	for _, c := range cards {
		in[c.Key] = true
	}
	done := make(map[string]bool, len(cards))
	ready := func(c Card) bool {
		for _, d := range c.DependsOn {
			if in[d] && !done[d] {
				return false
			}
		}
		return true
	}
	order := make([]Card, 0, len(cards))
	for len(order) < len(cards) {
		i := slices.IndexFunc(cards, func(c Card) bool { return !done[c.Key] && ready(c) })
		if i < 0 {
			return nil, Errorf(Invalid, "dependency cycle: %s", strings.Join(depCycle(cards, in, done), " -> "))
		}
		done[cards[i].Key] = true
		order = append(order, cards[i])
	}
	return order, nil
}

// depCycle follows the depends_on of the cards not yet done, each of which waits on another such
// card in the set, until a key repeats, and returns that cycle with its first key repeated last.
func depCycle(cards []Card, in, done map[string]bool) []string {
	byKey := make(map[string]Card, len(cards))
	for _, c := range cards {
		byKey[c.Key] = c
	}
	i := slices.IndexFunc(cards, func(c Card) bool { return !done[c.Key] })
	path := []string{cards[i].Key}
	for {
		next := ""
		for _, d := range byKey[path[len(path)-1]].DependsOn {
			if in[d] && !done[d] {
				next = d
				break
			}
		}
		if at := slices.Index(path, next); at >= 0 {
			return append(path[at:], next)
		}
		path = append(path, next)
	}
}
