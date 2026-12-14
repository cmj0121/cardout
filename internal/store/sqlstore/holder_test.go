package sqlstore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func TestSetStatusMoves(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)

	_, err := s.SetStatus(ctx, ka(3), "verifying", "skip", claude)
	wantCode(t, err, core.Invalid)
	_, err = s.SetStatus(ctx, ka(3), "planning", " ", claude)
	wantCode(t, err, core.Invalid)

	for _, step := range [][2]string{{"queued", "planning"}, {"planning", "processing"}, {"processing", "verifying"}, {"verifying", "processing"}} {
		card, err := s.SetStatus(ctx, ka(3), step[1], "to "+step[1], claude)
		if err != nil {
			t.Fatalf("%v: %v", step, err)
		}
		e := last(card)
		if card.Status != step[1] || e.Kind != "status" || e.From != step[0] || e.To != step[1] || e.Text != "to "+step[1] {
			t.Fatalf("%v: card = %+v, event = %+v", step, card, e)
		}
		if card.Pick == nil || card.Pick.Agent != "claude" || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) || card.UpdatedAt != e.At {
			t.Fatalf("%v: pick = %+v", step, card.Pick)
		}
	}
	for _, to := range []string{"merged", "closed", "blocked", "initial", "queued", "bogus"} {
		_, err = s.SetStatus(ctx, ka(3), to, "x", claude)
		wantCode(t, err, core.Invalid)
	}
}

func TestRenewCard(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)

	clock.advance(20 * time.Minute)
	card, err := s.RenewCard(ctx, ka(3), claude)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if e.Kind != "renew" || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("event = %+v, pick = %+v", e, card.Pick)
	}
	clock.advance(20 * time.Minute)
	if c, _ := s.GetCard(ctx, ka(3)); c.Pick == nil {
		t.Fatal("renewed lease expired early")
	}
	clock.advance(10 * time.Minute)
	if c, _ := s.GetCard(ctx, ka(3)); c.Pick != nil {
		t.Fatalf("lease outlived handle time: %+v", c.Pick)
	}

	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nhandle_time: 5m\n")
	giveAC(t, s, ka(4))
	queue(t, s, ka(4))
	mustPick(t, s, ka(4), agentA)
	clock.advance(5 * time.Minute)
	if c, _ := s.GetCard(ctx, ka(4)); c.Pick != nil {
		t.Fatalf("synced handle time ignored: %+v", c.Pick)
	}
}

func TestFailVerify(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	_, err := s.FailVerify(ctx, ka(3), "x", claude)
	wantCode(t, err, core.Invalid)
	setStatus(t, s, ka(3), "verifying")
	_, err = s.FailVerify(ctx, ka(3), "", claude)
	wantCode(t, err, core.Invalid)

	for i := 1; i <= 3; i++ {
		card, err := s.FailVerify(ctx, ka(3), fmt.Sprintf("fail %d", i), claude)
		if err != nil {
			t.Fatal(err)
		}
		e := last(card)
		want := "processing"
		if i == 3 {
			want = "blocked"
		}
		if card.Status != want || card.VerifyFailures != i || e.Kind != "fail" || e.From != "verifying" || e.To != want {
			t.Fatalf("fail %d: card = %+v, event = %+v", i, card, e)
		}
		if (card.Pick == nil) != (i == 3) {
			t.Fatalf("fail %d: pick = %+v", i, card.Pick)
		}
		if i < 3 {
			if _, err := s.SetStatus(ctx, ka(3), "verifying", "retry", claude); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPassCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	_, err := s.PassCard(ctx, ka(3), "ok", claude)
	wantCode(t, err, core.Invalid)
	setStatus(t, s, ka(3), "verifying")

	card, err := s.PassCard(ctx, ka(3), "all green", claude)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Status != "verifying" || card.Pick == nil || e.Kind != "pass" || e.Text != "all green" ||
		card.PassedAt == nil || *card.PassedAt != e.At || card.MergeDueAt == nil || *card.MergeDueAt != e.At ||
		card.MergeChecks != 0 || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("card = %+v, event = %+v", card, e)
	}

	card, err = s.SetStatus(ctx, ka(3), "processing", "change request", claude)
	if err != nil {
		t.Fatal(err)
	}
	if card.PassedAt != nil || card.MergeDueAt != nil || card.MergeChecks != 0 {
		t.Fatalf("change request kept pass: %+v", card)
	}
}

func TestBlockReleaseClose(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	held := map[string]core.Actor{}
	for _, k := range []string{ka(3), ka(4), ka(5)} {
		giveAC(t, s, k)
		queue(t, s, k)
		held[k] = hold(t, s, k, agentA)
	}

	_, err := s.BlockCard(ctx, ka(3), " ", "", held[ka(3)])
	wantCode(t, err, core.Invalid)
	card, err := s.BlockCard(ctx, ka(3), "needs a decision", "", held[ka(3)])
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Status != "blocked" || card.Pick != nil || e.Kind != "block" || e.From != "queued" || e.To != "blocked" || e.Text != "needs a decision" {
		t.Fatalf("block: card = %+v, event = %+v", card, e)
	}

	card, err = s.ReleaseCard(ctx, ka(4), "", held[ka(4)])
	if err != nil {
		t.Fatal(err)
	}
	if e := last(card); card.Pick != nil || card.Status != "queued" || e.Kind != "release" || e.Text != "Released" {
		t.Fatalf("release: card = %+v, event = %+v", card, e)
	}

	closed, err := s.CloseCard(ctx, ka(5), "duplicate", held[ka(5)])
	if err != nil {
		t.Fatal(err)
	}
	card = closed.Card
	if e := last(card); card.Status != "closed" || card.Pick != nil || e.Kind != "close" || e.Actor != agentA {
		t.Fatalf("close: card = %+v, event = %+v", card, e)
	}
}
