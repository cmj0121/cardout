package sqlstore

import (
	"context"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func TestLinkCard(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)

	_, err := s.LinkCard(ctx, ka(3), nil, nil, claude)
	wantCode(t, err, core.Invalid)
	_, err = s.LinkCard(ctx, ka(3), new("feat/x"), nil, human)
	wantCode(t, err, core.Invalid)

	clock.advance(20 * time.Minute)
	card, err := s.LinkCard(ctx, ka(3), new(" feat/x "), nil, claude)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if e.Kind != "link" || e.Text != "Branch set to feat/x" || e.Actor != agentA ||
		card.Branch == nil || *card.Branch != "feat/x" || card.PR != nil || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("event = %+v, card = %+v", e, card)
	}

	card, err = s.LinkCard(ctx, ka(3), nil, new("https://github.com/cmj/cardout/pull/7"), claude)
	if err != nil {
		t.Fatal(err)
	}
	e = last(card)
	if e.Kind != "link" || e.Text != "Pull request set to https://github.com/cmj/cardout/pull/7" ||
		*card.Branch != "feat/x" || card.PR == nil || *card.PR != "https://github.com/cmj/cardout/pull/7" {
		t.Fatalf("event = %+v, card = %+v", e, card)
	}
}
