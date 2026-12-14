package sqlstore

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
)

func TestOptionsRandAndLogger(t *testing.T) {
	var log bytes.Buffer
	s := openStore(t, WithLogger(zerolog.New(&log)), WithRand(bytes.NewReader([]byte{0xDE, 0xAD, 0xBE, 0xEF})))
	ctx := context.Background()
	repo, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/one"})
	if err != nil || repo.Hash != "DEADBEEF" {
		t.Fatalf("repo = %+v, %v", repo, err)
	}
	// the source ran dry: the failure is the reader's, not a store code
	_, err = s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/two"})
	if err == nil || core.CodeOf(err) != "" || !strings.Contains(err.Error(), "EOF") {
		t.Fatalf("err = %v, want the reader's EOF", err)
	}
}

// UpdateCard stacks a card as StackCard does, and clears the stack on a blank base.
func TestUpdateCardStackedOn(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	_, err := s.UpdateCard(ctx, ka(2), core.CardPatch{SetStackedOn: true, StackedOn: new(ka(3))}, human)
	wantCode(t, err, core.Invalid)
	c, err := s.UpdateCard(ctx, ka(3), core.CardPatch{SetStackedOn: true, StackedOn: new(" " + strings.ToLower(ka(4)) + " ")}, human)
	if err != nil || c.StackedOn == nil || *c.StackedOn != ka(4) || last(c).Text != "Stacked on "+ka(4) {
		t.Fatalf("stacked = %+v, %v", c.StackedOn, err)
	}
	c, err = s.UpdateCard(ctx, ka(3), core.CardPatch{SetStackedOn: true, StackedOn: new("  ")}, human)
	if err != nil || c.StackedOn != nil || last(c).Text != "Stack cleared" {
		t.Fatalf("cleared = %+v, %v", c.StackedOn, err)
	}
}
