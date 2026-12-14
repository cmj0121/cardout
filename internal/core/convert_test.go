// Tests of conversion planning.

package core

import (
	"slices"
	"strings"
	"testing"
)

// board is an epic e holding a story s, which holds the tasks t1 and t2 and the bug b.
func board() []Card {
	return []Card{
		{Key: "e", Type: "epic", Status: "queued", Derived: true},
		{Key: "s", Type: "story", Status: "queued", Derived: true, Parent: new("e")},
		{Key: "t1", Type: "task", Status: "initial", Parent: new("s")},
		{Key: "t2", Type: "task", Status: "queued", Parent: new("s")},
		{Key: "b", Type: "bug", Status: "initial", Parent: new("s")},
	}
}

func cardOf(t *testing.T, cards []Card, key string) Card {
	t.Helper()
	i := slices.IndexFunc(cards, func(c Card) bool { return c.Key == key })
	if i < 0 {
		t.Fatalf("no card %s", key)
	}
	return cards[i]
}

// planned checks the type and parent ("" = top level) the plan gives each listed card.
func planned(t *testing.T, v *ConversionPlan, want map[string][2]string) {
	t.Helper()
	for key, w := range want {
		if v.Types[key] != w[0] || deref(v.Parents[key]) != w[1] {
			t.Errorf("%s: type %s parent %q, want type %s parent %q", key, v.Types[key], deref(v.Parents[key]), w[0], w[1])
		}
	}
}

func TestConvertModes(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		want     []string
	}{
		{"epic", "story", []string{ModeDemote, ModeDetach}},
		{"story", "bug", []string{ModeDemote, ModeDetach}},
		{"task", "story", []string{ModeWrap, ModePromote, ModeDetach}},
		{"story", "epic", []string{ModeWrap, ModePromote, ModeDetach}},
		{"task", "bug", nil},
	} {
		if got := convertModes(tc.from, tc.to); !slices.Equal(got, tc.want) {
			t.Errorf("%s -> %s: modes %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestPlanConversion(t *testing.T) {
	cards := board()
	for _, tc := range []struct {
		name string
		key  string
		in   Convert
		wrap string
		want map[string][2]string
	}{
		{name: "task to bug keeps its place", key: "t1", in: Convert{Type: "bug"},
			want: map[string][2]string{"t1": {"bug", "s"}}},
		{name: "task to story moves beneath the epic", key: "t1", in: Convert{Type: "story"},
			want: map[string][2]string{"t1": {"story", "e"}}},
		{name: "demote shifts every card beneath", key: "e", in: Convert{Type: "story", Mode: ModeDemote},
			want: map[string][2]string{"e": {"story", ""}, "s": {"task", "e"}, "t1": {"task", "e"}, "t2": {"task", "e"}, "b": {"bug", "e"}}},
		{name: "detach moves the cards beneath to the parent's place", key: "s", in: Convert{Type: "task", Mode: ModeDetach},
			want: map[string][2]string{"s": {"task", ""}, "t1": {"task", ""}, "t2": {"task", ""}, "b": {"bug", ""}}},
		{name: "wrap holds the cards beneath in a new card", key: "s", in: Convert{Type: "epic", Mode: ModeWrap}, wrap: "story",
			want: map[string][2]string{"s": {"epic", ""}, "t1": {"task", WrapKey}, "t2": {"task", WrapKey}, "b": {"bug", WrapKey}}},
		{name: "promote shifts every card beneath", key: "s", in: Convert{Type: "epic", Mode: ModePromote},
			want: map[string][2]string{"s": {"epic", ""}, "t1": {"story", "s"}, "t2": {"story", "s"}, "b": {"story", "s"}}},
	} {
		v, err := PlanConversion(cardOf(t, cards, tc.key), tc.in, cards)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if v.Wrap != tc.wrap || v.Root.Key != tc.key || v.In != tc.in || v.Subtree[0] != tc.key || len(v.Cards) != len(cards) {
			t.Errorf("%s: plan %+v", tc.name, v)
		}
		planned(t, v, tc.want)
	}
}

func TestPlanConversionRejects(t *testing.T) {
	picked := board()
	picked[2].Pick = &Pick{Agent: "a"}
	started := board()
	started[3].Status = "processing"
	for _, tc := range []struct {
		name  string
		cards []Card
		key   string
		in    Convert
		code  Code
		say   string
	}{
		{"a picked card beneath", picked, "s", Convert{Type: "task", Mode: ModeDetach}, Forbidden, "cannot convert s while these cards are picked, processing, verifying or merged: t1"},
		{"a started card beneath", started, "e", Convert{Type: "story", Mode: ModeDetach}, Forbidden, ": t2"},
		{"cards beneath need a mode", board(), "s", Convert{Type: "task"}, Invalid, "give a mode, one of demote, detach"},
		{"task to bug takes no mode", board(), "t1", Convert{Type: "bug", Mode: ModeDetach}, Invalid, "turning a task into a bug takes no mode"},
		{"a mode of the other direction", board(), "s", Convert{Type: "task", Mode: ModeWrap}, Invalid, "mode wrap does not fit turning a story into a task: use one of demote, detach"},
		{"demote leaves tasks beneath a task", board(), "s", Convert{Type: "task", Mode: ModeDemote}, Invalid, "leaves t1 where it may not sit: a task can sit only beneath a story, not beneath a task"},
	} {
		_, err := PlanConversion(cardOf(t, tc.cards, tc.key), tc.in, tc.cards)
		if CodeOf(err) != tc.code || !strings.Contains(err.Error(), tc.say) {
			t.Errorf("%s: err = %v, want %s with %q", tc.name, err, tc.code, tc.say)
		}
	}
}

// A closed card takes nothing new beneath it, so a converted card skips a closed ancestor
// unless that card is its parent already.
func TestPlanConversionSkipsClosedAncestors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		epic   Card
		parent string
	}{
		{"open epic", Card{Key: "e", Type: "epic", Status: "queued", Derived: true}, "e"},
		{"epic derived closed", Card{Key: "e", Type: "epic", Status: "closed", Derived: true}, "e"},
		{"epic closed", Card{Key: "e", Type: "epic", Status: "closed"}, ""},
	} {
		cards := board()
		cards[0] = tc.epic
		v, err := PlanConversion(cardOf(t, cards, "t1"), Convert{Type: "story"}, cards)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		planned(t, v, map[string][2]string{"t1": {"story", tc.parent}})
	}
	// its own closed parent keeps it
	cards := board()
	cards[1].Status, cards[1].Derived = "closed", false
	v, err := PlanConversion(cardOf(t, cards, "t1"), Convert{Type: "bug"}, cards)
	if err != nil {
		t.Fatal(err)
	}
	planned(t, v, map[string][2]string{"t1": {"bug", "s"}})
}
