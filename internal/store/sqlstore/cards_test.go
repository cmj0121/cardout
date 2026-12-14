package sqlstore

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestListCardsFiltersAndCounts(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(6), "merged")
	setStatus(t, s, ka(7), "merged")
	setStatus(t, s, ka(5), "blocked")

	merged, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Status: []string{"merged"}})
	if err != nil || !slices.Equal(keys(merged), []string{ka(6), ka(7)}) {
		t.Fatalf("merged = %v, %v", keys(merged), err)
	}
	mixed, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA, Status: []string{"blocked", "queued"}, Type: []string{"bug", "epic"}})
	if !slices.Equal(keys(mixed), []string{ka(1), ka(5)}) {
		t.Fatalf("mixed = %v", keys(mixed))
	}
	none, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA, Status: []string{"closed"}})
	if none == nil || len(none) != 0 {
		t.Fatalf("none = %#v", none)
	}

	_, err = s.ListCards(ctx, core.CardFilter{})
	wantCode(t, err, core.Invalid)
	_, err = s.ListCards(ctx, core.CardFilter{Repo: repoA, Status: []string{"bogus"}})
	wantCode(t, err, core.Invalid)
	_, err = s.ListCards(ctx, core.CardFilter{Repo: repoA, Type: []string{"chore"}})
	wantCode(t, err, core.Invalid)

	counts, err := s.Counts(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, st := range core.Statuses {
		n, ok := counts[st]
		if !ok {
			t.Fatalf("status %s missing", st)
		}
		total += n
	}
	if len(counts) != len(core.Statuses) || counts["merged"] != 2 || counts["blocked"] != 1 || total != 8 {
		t.Fatalf("counts = %v", counts)
	}
	_, err = s.Counts(ctx, "00000000")
	wantCode(t, err, core.Invalid)
}

func TestListCardsQuery(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if _, err := s.UpdateCard(ctx, ka(8), core.CardPatch{Summary: new("Fix the Login FLOW")}, agentA); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string][]string{
		"":           keys(all),
		"  ":         keys(all),
		"STORY":      {ka(2), ka(6)},
		" task 7 ":   {ka(7)},
		"login flow": {ka(8)},
		"nothing":    {},
	} {
		got, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Query: q})
		if err != nil || got == nil || !slices.Equal(keys(got), want) {
			t.Errorf("query %q = %v, %v; want %v", q, keys(got), err, want)
		}
	}
	got, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Query: "task", Type: []string{"bug"}})
	if err != nil || len(got) != 0 {
		t.Errorf("query with type = %v, %v", keys(got), err)
	}
	if _, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Query: strings.Repeat("q", 200)}); err != nil {
		t.Errorf("200-char query: %v", err)
	}
	_, err = s.ListCards(ctx, core.CardFilter{Repo: repoA, Query: strings.Repeat("q", 201)})
	wantCode(t, err, core.Invalid)
}

func TestTreeAndAncestors(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	childKeys := func(n core.Node) []string {
		out := []string{}
		for _, c := range n.Children {
			out = append(out, c.Card.Key)
		}
		return out
	}

	tree, err := s.Tree(ctx, ka(1))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(childKeys(tree), []string{ka(2), ka(6), ka(8)}) {
		t.Fatalf("children = %v", childKeys(tree))
	}
	if !slices.Equal(childKeys(tree.Children[0]), []string{ka(3), ka(4), ka(5)}) {
		t.Fatalf("grandchildren = %v", childKeys(tree.Children[0]))
	}
	if leaf := tree.Children[2]; leaf.Children == nil || len(leaf.Children) != 0 {
		t.Fatalf("leaf children = %#v", leaf.Children)
	}
	if _, err := s.MoveCard(ctx, ka(5), core.Target{Before: ka(3)}, human); err != nil {
		t.Fatal(err)
	}
	story, _ := s.Tree(ctx, ka(2))
	if !slices.Equal(childKeys(story), []string{ka(5), ka(3), ka(4)}) {
		t.Fatalf("story children = %v", childKeys(story))
	}

	anc, err := s.Ancestors(ctx, ka(3))
	if err != nil || !slices.Equal(keys(anc), []string{ka(1), ka(2)}) {
		t.Fatalf("ancestors = %v, %v", keys(anc), err)
	}
	if root, _ := s.Ancestors(ctx, ka(1)); root == nil || len(root) != 0 {
		t.Fatalf("root ancestors = %#v", root)
	}
	_, err = s.GetCard(ctx, ka(99))
	wantCode(t, err, core.NotFound)
	_, err = s.Tree(ctx, ka(99))
	wantCode(t, err, core.NotFound)
	_, err = s.Ancestors(ctx, ka(99))
	wantCode(t, err, core.NotFound)
}

func TestDerivedStatus(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	status := func(key string) (string, bool) {
		t.Helper()
		c, err := s.GetCard(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		return c.Status, c.Derived
	}
	if st, d := status(ka(1)); st != "initial" || !d {
		t.Fatalf("fresh epic = %s, %v", st, d)
	}
	if st, d := status(ka(3)); st != "initial" || d {
		t.Fatalf("task = %s, %v", st, d)
	}

	queue(t, s, ka(4))
	if st, _ := status(ka(2)); st != "queued" {
		t.Fatalf("story with a queued child = %s", st)
	}
	setStatus(t, s, ka(4), "planning")
	if st, _ := status(ka(2)); st != "queued" {
		t.Fatalf("story with a started child = %s", st)
	}
	if st, _ := status(ka(1)); st != "queued" {
		t.Fatalf("epic with a started grandchild = %s", st)
	}

	for _, k := range []string{ka(3), ka(4), ka(5)} {
		setStatus(t, s, k, "closed")
	}
	if st, _ := status(ka(2)); st != "closed" {
		t.Fatalf("story of closed children = %s", st)
	}
	setStatus(t, s, ka(4), "merged")
	setStatus(t, s, ka(7), "merged")
	setStatus(t, s, ka(8), "closed")
	for _, k := range []string{ka(2), ka(6)} {
		if st, _ := status(k); st != "verifying" {
			t.Fatalf("story %s of done children = %s, want verifying", k, st)
		}
	}
	if st, _ := status(ka(1)); st != "queued" {
		t.Fatalf("epic of verifying stories = %s, want queued", st)
	}
	setStatus(t, s, ka(2), "merged")
	setStatus(t, s, ka(6), "merged")
	if st, _ := status(ka(1)); st != "verifying" {
		t.Fatalf("epic of merged stories = %s, want verifying", st)
	}
	setStatus(t, s, ka(1), "processing")
	if st, _ := status(ka(1)); st != "verifying" {
		t.Fatalf("stored non-outcome status leaked: %s", st)
	}
	setStatus(t, s, ka(1), "blocked")
	if st, _ := status(ka(1)); st != "blocked" {
		t.Fatalf("epic blocked by its goal verification = %s", st)
	}

	setStatus(t, s, ka(6), "closed")
	setStatus(t, s, ka(7), "processing")
	setStatus(t, s, ka(8), "processing")
	if st, d := status(ka(6)); st != "closed" || d {
		t.Fatalf("stored closed story = %s, %v", st, d)
	}

	tree, _ := s.Tree(ctx, ka(1))
	anc, _ := s.Ancestors(ctx, ka(3))
	list, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA, Type: []string{"epic"}})
	if tree.Card.Status != "queued" || anc[0].Status != "queued" || anc[1].Status != "merged" ||
		list[0].Status != "queued" || !list[0].Derived {
		t.Fatalf("tree = %s, ancestors = %+v, list = %+v", tree.Card.Status, anc, list)
	}
	counts, _ := s.Counts(ctx, repoA)
	if counts["processing"] != 2 || counts["queued"] != 1 || counts["blocked"] != 0 || counts["merged"] != 2 || counts["closed"] != 3 {
		t.Fatalf("counts = %v", counts)
	}

	for _, k := range []string{ka(1), ka(2)} {
		_, err := s.PickCard(ctx, k, nil, agentA)
		wantCode(t, err, core.Forbidden)
	}
}

func TestResolveKey(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	for _, tc := range []struct{ name, key, repo, want string }{
		{"full key unchanged", kb(1), "", kb(1)},
		{"full key ignores repo", ka(3), repoB, ka(3)},
		{"short key with repo", "CO-1", repoB, kb(1)},
		{"short key unique id", "CO-2", "", ka(2)},
		{"short key with no card", "CO-9", "", "CO-9"},
		{"not a key", "CO-0", "", "CO-0"},
		{"short key beyond the id range", "CO-99999999999", "", "CO-99999999999"},
		{"lowercase is not a key", "co-2", "", "co-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ResolveKey(ctx, tc.key, tc.repo)
			if err != nil || got != tc.want {
				t.Fatalf("ResolveKey(%q, %q) = %q, %v; want %q", tc.key, tc.repo, got, err, tc.want)
			}
		})
	}

	_, err := s.ResolveKey(ctx, "CO-1", "")
	if core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), ka(1)+", "+kb(1)) {
		t.Fatalf("ambiguous CO-1: %v; want invalid naming %s and %s", err, ka(1), kb(1))
	}

	if _, err := s.GetCard(ctx, "CO-9"); core.CodeOf(err) != core.NotFound {
		t.Fatalf("GetCard(CO-9) = %v, want not_found", err)
	}
}

func TestCardShortKey(t *testing.T) {
	s := fixture(t)
	c, err := s.GetCard(context.Background(), kb(1))
	if err != nil || c.ShortKey != "CO-1" {
		t.Fatalf("GetCard(%s).ShortKey = %q, %v; want CO-1", kb(1), c.ShortKey, err)
	}
	cards, err := s.ListCards(context.Background(), core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		if want := "CO-" + strings.TrimPrefix(c.Key, "CO-"+repoA+"-"); c.ShortKey != want {
			t.Errorf("%s shortKey = %q, want %q", c.Key, c.ShortKey, want)
		}
	}
}

// TestListCardsTouched: touched keeps the named cards with their ancestors, descendants,
// dependents and the cards stacked on them, in rank order, among the cards the other filters
// keep; it ignores a key that names no card of the repository and takes at most MaxTouched.
func TestListCardsTouched(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	depend(t, s, ka(4), human, ka(3))
	if _, err := s.StackCard(ctx, ka(5), new(ka(3)), human); err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, ka(3), "processing")
	for _, tc := range []struct {
		name string
		f    core.CardFilter
		want []string
	}{
		{name: "a leaf", f: core.CardFilter{Touched: []string{ka(3)}}, want: []string{ka(1), ka(2), ka(3), ka(4), ka(5)}},
		{name: "a goal", f: core.CardFilter{Touched: []string{ka(6)}}, want: []string{ka(1), ka(6), ka(7)}},
		{name: "unknown, another repo's and blank keys", f: core.CardFilter{Touched: []string{"CO-" + repoA + "-99", kb(1), "", "nope"}}, want: []string{}},
		{name: "with a status", f: core.CardFilter{Touched: []string{ka(3)}, Status: []string{"processing"}}, want: []string{ka(3)}},
		{name: "with a type", f: core.CardFilter{Touched: []string{ka(3)}, Type: []string{"bug", "epic"}}, want: []string{ka(1), ka(5)}},
		{name: "with a query", f: core.CardFilter{Touched: []string{ka(3), ka(8)}, Query: "task"}, want: []string{ka(3), ka(4), ka(8)}},
		{name: "none is no filter", f: core.CardFilter{Touched: []string{}}, want: []string{ka(1), ka(2), ka(3), ka(4), ka(5), ka(6), ka(7), ka(8)}},
	} {
		tc.f.Repo = repoA
		got, err := s.ListCards(ctx, tc.f)
		if err != nil || !slices.Equal(keys(got), tc.want) {
			t.Errorf("%s: cards = %v, %v, want %v", tc.name, keys(got), err, tc.want)
		}
	}
	// the cards come as a full list gives them: the story's status derived, the waiter waiting
	full, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Touched: []string{ka(3)}})
	if err != nil || !reflect.DeepEqual(got, full[:5]) {
		t.Errorf("touched cards = %+v, %v, want the first five of the full list", got, err)
	}
	if !got[1].Derived || got[1].Status != "queued" || !slices.Equal(got[3].WaitingOn, []string{ka(3)}) {
		t.Errorf("story = %s derived %v, waiter waits on %v", got[1].Status, got[1].Derived, got[3].WaitingOn)
	}

	many := make([]string, core.MaxTouched)
	for i := range many {
		many[i] = ka(i + 1)
	}
	if got, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Touched: many}); err != nil || len(got) != 8 {
		t.Errorf("%d keys = %d cards, %v, want all 8", len(many), len(got), err)
	}
	_, err = s.ListCards(ctx, core.CardFilter{Repo: repoA, Touched: append(many, ka(101))})
	wantCode(t, err, core.Invalid)
	_, err = s.ListCards(ctx, core.CardFilter{Repo: "00000000", Touched: []string{ka(1)}})
	wantCode(t, err, core.Invalid)
}
