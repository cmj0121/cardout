// The cards a board reads again after some of them were written.

package core

// Touched returns the keys of the cards of cards, one repository's, that a write to the cards
// keys name may have changed as a list shows them: those cards themselves, their ancestors at
// every level (an epic's or story's status is derived from the cards beneath it), their
// descendants, the cards that depend on one of them (their WaitingOn and ClosedDeps) and the
// cards stacked on one of them. A key that names none of cards is ignored.
func Touched(cards []Card, keys []string) map[string]bool {
	parent := make(map[string]string, len(cards))
	children := map[string][]string{}
	for _, c := range cards {
		if c.Parent != nil {
			parent[c.Key] = *c.Parent
			children[*c.Parent] = append(children[*c.Parent], c.Key)
		}
	}
	named := map[string]bool{}
	for _, k := range keys {
		named[k] = true
	}
	out := map[string]bool{}
	var below func(key string)
	below = func(key string) {
		for _, k := range children[key] {
			if !out[k] {
				out[k] = true
				below(k)
			}
		}
	}
	for _, c := range cards {
		if !named[c.Key] {
			continue
		}
		out[c.Key] = true
		// a stored cycle of parents ends the walk at the first card seen twice
		seen := map[string]bool{c.Key: true}
		for p, ok := parent[c.Key]; ok && !seen[p]; p, ok = parent[p] {
			seen[p] = true
			out[p] = true
		}
		below(c.Key)
	}
	for _, c := range cards {
		if c.StackedOn != nil && named[*c.StackedOn] {
			out[c.Key] = true
		}
		for _, d := range c.DependsOn {
			if named[d] {
				out[c.Key] = true
			}
		}
	}
	return out
}
