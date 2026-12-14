// Tests of the dependency order.

package core

import (
	"slices"
	"testing"
)

func cardKeys(cards []Card) []string {
	out := make([]string, len(cards))
	for i, c := range cards {
		out[i] = c.Key
	}
	return out
}

func TestOrderByDeps(t *testing.T) {
	dep := func(key string, on ...string) Card { return Card{Key: key, DependsOn: on} }
	for _, tc := range []struct {
		name  string
		cards []Card
		want  []string
	}{
		{name: "empty", want: []string{}},
		{name: "no dependencies keeps rank", cards: []Card{dep("a"), dep("b"), dep("c")}, want: []string{"a", "b", "c"}},
		{name: "a dependency goes first", cards: []Card{dep("a", "c"), dep("b"), dep("c")}, want: []string{"b", "c", "a"}},
		{name: "a chain", cards: []Card{dep("a", "b"), dep("b", "c"), dep("c")}, want: []string{"c", "b", "a"}},
		{name: "outside the set is ignored", cards: []Card{dep("a", "x"), dep("b", "a")}, want: []string{"a", "b"}},
	} {
		got, err := OrderByDeps(tc.cards)
		if err != nil || !slices.Equal(cardKeys(got), tc.want) {
			t.Errorf("%s: order = %v, %v, want %v", tc.name, cardKeys(got), err, tc.want)
		}
	}
}

func TestOrderByDepsCycle(t *testing.T) {
	dep := func(key string, on ...string) Card { return Card{Key: key, DependsOn: on} }
	for _, tc := range []struct {
		cards []Card
		want  string
	}{
		{[]Card{dep("a", "b"), dep("b", "a")}, "dependency cycle: a -> b -> a"},
		{[]Card{dep("a"), dep("b", "x", "c"), dep("c", "d"), dep("d", "c")}, "dependency cycle: c -> d -> c"},
		{[]Card{dep("a", "a")}, "dependency cycle: a -> a"},
	} {
		_, err := OrderByDeps(tc.cards)
		if CodeOf(err) != Invalid || err.Error() != tc.want {
			t.Errorf("err = %v, want %q", err, tc.want)
		}
	}
}
