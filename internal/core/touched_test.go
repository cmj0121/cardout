// Tests of the cards a write to some of them may have changed.

package core

import (
	"slices"
	"testing"
)

func TestTouched(t *testing.T) {
	under := func(key, parent string) Card { return Card{Key: key, Parent: &parent} }
	cards := []Card{
		{Key: "epic"},
		under("story", "epic"),
		under("task", "story"),
		under("sibling", "story"),
		under("aunt", "epic"),
		under("cousin", "aunt"),
		{Key: "waiter", DependsOn: []string{"other", "task"}},
		{Key: "waits on waiter", DependsOn: []string{"waiter"}},
		{Key: "stacked", StackedOn: new("task")},
		{Key: "stacked on stacked", StackedOn: new("stacked")},
		{Key: "loose"},
		// stored cycles, which no write makes: the walks end
		under("loop a", "loop b"),
		under("loop b", "loop a"),
	}
	for _, tc := range []struct {
		name string
		keys []string
		want []string
	}{
		{name: "no keys"},
		{name: "unknown keys are ignored", keys: []string{"nope", ""}},
		{name: "a leaf brings its ancestors at every level, its dependents and the cards stacked on it", keys: []string{"task"},
			want: []string{"epic", "stacked", "story", "task", "waiter"}},
		{name: "a goal brings its ancestors and every card beneath it", keys: []string{"story"},
			want: []string{"epic", "sibling", "story", "task"}},
		{name: "the top brings the whole tree", keys: []string{"epic"},
			want: []string{"aunt", "cousin", "epic", "sibling", "story", "task"}},
		{name: "what derives from a card it only brought is left out", keys: []string{"waiter"},
			want: []string{"waiter", "waits on waiter"}},
		{name: "several keys, one unknown, one twice", keys: []string{"loose", "nope", "cousin", "loose"},
			want: []string{"aunt", "cousin", "epic", "loose"}},
		{name: "a cycle of parents ends", keys: []string{"loop a"}, want: []string{"loop a", "loop b"}},
	} {
		var got []string
		for key := range Touched(cards, tc.keys) {
			got = append(got, key)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: Touched(%v) = %v, want %v", tc.name, tc.keys, got, tc.want)
		}
	}
}
