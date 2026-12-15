package sqlstore

import (
	"context"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

// pages reads f a page of limit cards at a time to its end, returning the keys of each page.
func pages(t *testing.T, s *SQL, f core.CardFilter, limit int) [][]string {
	t.Helper()
	var out [][]string
	cursor := ""
	for range 20 {
		p, err := s.ListCardsPage(context.Background(), f, limit, cursor)
		if err != nil {
			t.Fatalf("ListCardsPage %+v after %q: %v", f, cursor, err)
		}
		if p.Cards == nil {
			t.Fatal("a page's cards are nil")
		}
		out = append(out, keys(p.Cards))
		if p.Next == "" {
			return out
		}
		cursor = p.Next
	}
	t.Fatal("the list never ended")
	return nil
}

func TestListCardsPageWalksEveryCardOnce(t *testing.T) {
	s := fixture(t)
	all, err := s.ListCards(context.Background(), core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	got := pages(t, s, core.CardFilter{Repo: repoA}, 3)
	if len(got) != 3 || len(got[0]) != 3 || len(got[1]) != 3 || len(got[2]) != 2 {
		t.Fatalf("pages = %v", got)
	}
	if flat := slices.Concat(got...); !slices.Equal(flat, keys(all)) {
		t.Fatalf("pages = %v, want %v", flat, keys(all))
	}
	// the cards of a page are full: the same as the list's
	p, _ := s.ListCardsPage(context.Background(), core.CardFilter{Repo: repoA}, 3, "")
	for i, c := range p.Cards {
		if c.Subject != all[i].Subject || c.Status != all[i].Status || c.AC == nil || c.ShortKey == "" {
			t.Fatalf("page card %d = %+v, want %+v", i, c, all[i])
		}
	}
	// a limit that ends on the last card leaves no next page
	if got := pages(t, s, core.CardFilter{Repo: repoA}, 4); len(got) != 2 || len(got[1]) != 4 {
		t.Fatalf("pages of 4 = %v", got)
	}
}

func TestListCardsPageFilters(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(3), "merged")
	setStatus(t, s, ka(4), "merged")
	setStatus(t, s, ka(5), "merged")
	for _, tc := range []struct {
		f    core.CardFilter
		want [][]string
	}{
		{core.CardFilter{Type: []string{"task"}}, [][]string{{ka(3), ka(4)}, {ka(7), ka(8)}}},
		// story 2 is verifying as its children merged: the page filters on the derived status
		{core.CardFilter{Status: []string{"verifying", "merged"}}, [][]string{{ka(2), ka(3)}, {ka(4), ka(5)}}},
		{core.CardFilter{Query: "STORY"}, [][]string{{ka(2), ka(6)}}},
		{core.CardFilter{Parent: ka(2)}, [][]string{{ka(3), ka(4)}, {ka(5)}}},
		{core.CardFilter{Parent: ka(1), Type: []string{"story"}}, [][]string{{ka(2), ka(6)}}},
		{core.CardFilter{Parent: "CO-NOPE-1"}, [][]string{{}}},
		{core.CardFilter{Touched: []string{ka(7)}}, [][]string{{ka(1), ka(6)}, {ka(7)}}},
	} {
		tc.f.Repo = repoA
		if got := pages(t, s, tc.f, 2); !slices.EqualFunc(got, tc.want, slices.Equal) {
			t.Errorf("%+v: pages = %v, want %v", tc.f, got, tc.want)
		}
		// ListCards keeps the same cards
		list, err := s.ListCards(ctx, tc.f)
		if err != nil || !slices.Equal(keys(list), slices.Concat(tc.want...)) {
			t.Errorf("%+v: ListCards = %v, %v", tc.f, keys(list), err)
		}
	}
}

func TestListCardsPageCursorSurvivesWrites(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	f := core.CardFilter{Repo: repoA}
	first, err := s.ListCardsPage(ctx, f, 3, "")
	if err != nil || !slices.Equal(keys(first.Cards), []string{ka(1), ka(2), ka(3)}) || first.Next == "" {
		t.Fatalf("first = %v, %q, %v", keys(first.Cards), first.Next, err)
	}
	// a card before the cursor moves, and the cursor's own card is gone
	if _, err := s.MoveCard(ctx, ka(2), core.Target{Before: ka(1)}, human); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"DELETE FROM activity WHERE card = ?", "DELETE FROM cards WHERE key = ?"} {
		if _, err := s.db.Exec(s.q(q), ka(3)); err != nil {
			t.Fatal(err)
		}
	}
	next, err := s.ListCardsPage(ctx, f, 3, first.Next)
	if err != nil || !slices.Equal(keys(next.Cards), []string{ka(4), ka(5), ka(6)}) {
		t.Fatalf("next = %v, %v", keys(next.Cards), err)
	}
}

func TestListCardsPageLimitsAndCursors(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	f := core.CardFilter{Repo: repoA}
	for _, limit := range []int{0, -1, core.MaxCardPage + 1} {
		p, err := s.ListCardsPage(ctx, f, limit, "")
		if err != nil || len(p.Cards) != 8 || p.Next != "" {
			t.Errorf("limit %d = %d cards, %q, %v", limit, len(p.Cards), p.Next, err)
		}
	}
	for _, c := range []string{"x", "!!", core.CardCursor{Rank: 1, ID: 1}.Encode() + "A"} {
		_, err := s.ListCardsPage(ctx, f, 2, c)
		wantCode(t, err, core.Invalid)
	}
	// a cursor past every card is an empty last page
	p, err := s.ListCardsPage(ctx, f, 2, core.CardCursor{Rank: 1 << 60, ID: 1}.Encode())
	if err != nil || len(p.Cards) != 0 || p.Cards == nil || p.Next != "" {
		t.Fatalf("past the end = %#v, %v", p, err)
	}
	_, err = s.ListCardsPage(ctx, core.CardFilter{}, 2, "")
	wantCode(t, err, core.Invalid)
	_, err = s.ListCardsPage(ctx, core.CardFilter{Repo: repoA, Status: []string{"bogus"}}, 2, "")
	wantCode(t, err, core.Invalid)
	_, err = s.ListCardsPage(ctx, core.CardFilter{Repo: repoA, Type: []string{"chore"}}, 2, "")
	wantCode(t, err, core.Invalid)
	_, err = s.ListCardsPage(ctx, core.CardFilter{Repo: repoA, Touched: make([]string, core.MaxTouched+1)}, 2, "")
	wantCode(t, err, core.Invalid)
}

// A page loads the full rows of its own cards alone: a card past it that would not load does not
// fail it.
func TestListCardsPageLoadsOnlyItsRows(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if _, err := s.db.Exec(s.q("UPDATE cards SET ac = 'not json' WHERE key = ?"), ka(8)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListCards(ctx, core.CardFilter{Repo: repoA}); err == nil {
		t.Fatal("ListCards loaded the broken card")
	}
	p, err := s.ListCardsPage(ctx, core.CardFilter{Repo: repoA}, 3, "")
	if err != nil || len(p.Cards) != 3 {
		t.Fatalf("page = %v, %v", keys(p.Cards), err)
	}
}
