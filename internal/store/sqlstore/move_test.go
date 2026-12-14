package sqlstore

import (
	"context"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestMoveCardReorders(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	beforeB, _ := s.ListCards(ctx, core.CardFilter{Repo: repoB})

	moved, err := s.MoveCard(ctx, ka(7), core.Target{Before: ka(3)}, human)
	if err != nil {
		t.Fatal(err)
	}
	list := moved.Cards
	order := keys(list)
	if slices.Index(order, ka(7))+1 != slices.Index(order, ka(3)) {
		t.Fatalf("order = %v", order)
	}
	wantRanks(t, list)
	again, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if !slices.Equal(keys(again), order) {
		t.Fatalf("listed %v, moved %v", keys(again), order)
	}
	card, _ := s.GetCard(ctx, ka(7))
	if e := last(card); e.Kind != "reorder" || e.Text != "Moved before "+ka(3) || card.UpdatedAt != e.At {
		t.Fatalf("event = %+v", e)
	}

	moved, err = s.MoveCard(ctx, ka(1), core.Target{After: ka(8)}, human)
	if err != nil {
		t.Fatal(err)
	}
	list = moved.Cards
	if list[len(list)-1].Key != ka(1) || last(full(t, s, list[len(list)-1])).Text != "Moved after "+ka(8) {
		t.Fatalf("order = %v", keys(list))
	}
	afterB, _ := s.ListCards(ctx, core.CardFilter{Repo: repoB})
	if !slices.Equal(keys(afterB), keys(beforeB)) || afterB[0].Rank != beforeB[0].Rank {
		t.Fatalf("repo B changed: %v", keys(afterB))
	}
}

func TestMoveCardRejectsBadTargets(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	cases := []struct {
		key  string
		to   core.Target
		code core.Code
	}{
		{ka(1), core.Target{Before: kb(1)}, core.CrossRepo},
		{ka(1), core.Target{}, core.Invalid},
		{ka(1), core.Target{Before: ka(2), After: ka(3)}, core.Invalid},
		{ka(1), core.Target{Before: ka(1)}, core.Invalid},
		{ka(1), core.Target{Before: ka(99)}, core.NotFound},
		{ka(99), core.Target{Before: ka(1)}, core.NotFound},
	}
	for _, c := range cases {
		_, err := s.MoveCard(ctx, c.key, c.to, human)
		wantCode(t, err, c.code)
	}
}
