package sqlstore

import (
	"context"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestCloseCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(3), "verifying")
	setPick(t, s, ka(3))
	if c, _ := s.GetCard(ctx, ka(3)); c.Pick == nil || c.Pick.Agent != "claude" {
		t.Fatalf("pick fixture = %+v", c.Pick)
	}

	card, err := s.CloseCard(ctx, ka(3), "  Superseded by PR #20 ", human)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card.Card)
	if card.Status != "closed" || card.Pick != nil || card.UpdatedAt != e.At || card.StackedBlocked == nil || len(card.StackedBlocked) != 0 {
		t.Fatalf("card = %+v", card)
	}
	if e.Kind != "close" || e.From != "verifying" || e.To != "closed" || e.Text != "Superseded by PR #20" {
		t.Fatalf("event = %+v", e)
	}

	_, err = s.CloseCard(ctx, ka(3), "no", human)
	wantCode(t, err, core.Forbidden)
	_, err = s.CloseCard(ctx, ka(4), " ", human)
	wantCode(t, err, core.Invalid)
	_, err = s.CloseCard(ctx, ka(99), "x", human)
	wantCode(t, err, core.NotFound)
}

func TestCloseMergedCardHumanOnly(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	stack(t, s, ka(8), ka(7), human)
	setStatus(t, s, ka(7), "merged")
	for _, by := range []core.Actor{agentA, core.System} {
		_, err := s.CloseCard(ctx, ka(7), "tidy", by)
		wantCode(t, err, core.Forbidden)
	}
	card, err := s.CloseCard(ctx, ka(7), "tidy", human)
	if err != nil {
		t.Fatal(err)
	}
	if e := last(card.Card); card.Status != "closed" || e.Kind != "close" || e.From != "merged" || e.Actor != human {
		t.Fatalf("card = %+v", card)
	}
	if card.StackedBlocked == nil || len(card.StackedBlocked) != 0 {
		t.Fatalf("closing a merged card blocked %v", card.StackedBlocked)
	}
	if c, _ := s.GetCard(ctx, ka(8)); c.Status == "blocked" {
		t.Fatalf("closing a merged base blocked its stack")
	}
	_, err = s.CloseCard(ctx, ka(7), "again", human)
	wantCode(t, err, core.Forbidden)
}

func TestCloseMerged(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	passed(t, s, ka(3))
	res, err := s.MergeCheck(ctx, repoA, core.MergeScan{Landed: []core.Landing{{Key: ka(3)}}, Checked: []string{ka(3)}}, core.System)
	if err != nil || !slices.Equal(res.Merged, []string{ka(3)}) {
		t.Fatalf("agent-merged PR not marked merged: %+v, %v", res, err)
	}
	setStatus(t, s, ka(4), "merged")
	setStatus(t, s, ka(5), "closed")
	setStatus(t, s, ka(7), "verifying")
	setStatus(t, s, ka(8), "merged")
	setStatus(t, s, kb(1), "merged")

	for _, by := range []core.Actor{agentA, core.System} {
		_, err := s.CloseMerged(ctx, repoA, "tidy", by)
		wantCode(t, err, core.Forbidden)
	}
	if c, _ := s.GetCard(ctx, ka(3)); c.Status != "merged" {
		t.Fatalf("refused bulk close changed %s: %s", ka(3), c.Status)
	}
	_, err = s.CloseMerged(ctx, repoA, " ", human)
	wantCode(t, err, core.Invalid)
	_, err = s.CloseMerged(ctx, "00000000", "tidy", human)
	wantCode(t, err, core.Invalid)

	closed, err := s.CloseMerged(ctx, repoA, "  tidy up ", human)
	if err != nil {
		t.Fatal(err)
	}
	// Story 2 of 3, 4 (merged) and 5 (closed) is verifying its goal, not merged.
	if !slices.Equal(keys(closed), []string{ka(3), ka(4), ka(8)}) {
		t.Fatalf("closed = %v", keys(closed))
	}
	for _, k := range keys(closed) {
		c, _ := s.GetCard(ctx, k)
		e := last(c)
		if c.Status != "closed" || e.Kind != "close" || e.From != "merged" || e.To != "closed" || e.Text != "tidy up" || e.Actor != human {
			t.Fatalf("%s = %s, last %+v", k, c.Status, e)
		}
	}
	c3, _ := s.GetCard(ctx, ka(3))
	if !slices.ContainsFunc(c3.Activity, func(e core.Event) bool { return e.Kind == "merge" && e.To == "merged" }) {
		t.Fatalf("merge event lost: %+v", c3.Activity)
	}
	if c, _ := s.GetCard(ctx, ka(7)); c.Status != "verifying" {
		t.Fatalf("%s = %s", ka(7), c.Status)
	}
	if c, _ := s.GetCard(ctx, kb(1)); c.Status != "merged" {
		t.Fatalf("other repo's card = %s", c.Status)
	}
	if again, err := s.CloseMerged(ctx, repoA, "tidy", human); err != nil || again == nil || len(again) != 0 {
		t.Fatalf("second bulk close = %v, %v", again, err)
	}
}

func TestUnblock(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(5), "blocked")
	setPick(t, s, ka(5))

	for _, to := range []string{"merged", "blocked", "bogus"} {
		_, err := s.Unblock(ctx, ka(5), to, "x", human)
		wantCode(t, err, core.Invalid)
	}
	_, err := s.Unblock(ctx, ka(5), "planning", "", human)
	wantCode(t, err, core.Invalid)
	_, err = s.Unblock(ctx, ka(4), "planning", "x", human)
	wantCode(t, err, core.Forbidden)
	_, err = s.Unblock(ctx, ka(99), "planning", "x", human)
	wantCode(t, err, core.NotFound)

	setStatus(t, s, ka(4), "blocked")
	if c, err := s.Unblock(ctx, ka(4), "queued", "ready again", human); err != nil || c.Status != "queued" {
		t.Fatalf("unblock to queued = %+v, %v", c, err)
	}

	card, err := s.Unblock(ctx, ka(5), "planning", "Only #/ paths are allowed", human)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Status != "planning" || card.Pick != nil || e.Kind != "status" || e.From != "blocked" || e.To != "planning" ||
		e.Actor != human {
		t.Fatalf("card = %+v, event = %+v", card, e)
	}
}

func TestUnblockResetsCounters(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	setStatus(t, s, ka(3), "verifying")
	if _, err := s.PassCard(ctx, ka(3), "ok", claude); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FailVerify(ctx, ka(3), "flaky", claude); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(s.q("UPDATE cards SET passed_at = 'x', merge_due_at = 'x', merge_checks = 2 WHERE key = ?"), ka(3)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BlockCard(ctx, ka(3), "stuck", "", claude); err != nil {
		t.Fatal(err)
	}
	card, err := s.Unblock(ctx, ka(3), "processing", "go on", human)
	if err != nil {
		t.Fatal(err)
	}
	if card.VerifyFailures != 0 || card.MergeChecks != 0 || card.MergeDueAt != nil || card.PassedAt != nil || card.Status != "processing" {
		t.Fatalf("card = %+v", card)
	}
}
