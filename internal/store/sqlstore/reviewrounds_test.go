package sqlstore

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestRequestChangesCountsRoundsAndBlocks(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if _, _, err := s.SyncRules(ctx, repoA, []byte("version: 1\nblocked:\n  max_review_rounds: 2\n"), core.SourceAgent, agentA); err != nil {
		t.Fatal(err)
	}
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)

	_, err := s.RequestChanges(ctx, ka(3), "too early", claude)
	wantCode(t, err, core.Invalid)
	setStatus(t, s, ka(3), "verifying")
	_, err = s.RequestChanges(ctx, ka(3), " ", claude)
	wantCode(t, err, core.Invalid)
	if _, err := s.PassCard(ctx, ka(3), "ok", claude); err != nil {
		t.Fatal(err)
	}

	card, err := s.RequestChanges(ctx, ka(3), "PR 收到 Request changes（第 1/2 次）", claude)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Status != "processing" || card.ReviewRounds != 1 || card.VerifyFailures != 0 || card.Pick == nil ||
		card.PassedAt != nil || card.MergeDueAt != nil || e.Kind != "status" || e.From != "verifying" || e.To != "processing" {
		t.Fatalf("round 1: card = %+v, event = %+v", card, e)
	}

	if _, err := s.SetStatus(ctx, ka(3), "verifying", "fixed", claude); err != nil {
		t.Fatal(err)
	}
	card, err = s.RequestChanges(ctx, ka(3), "again", claude)
	if err != nil {
		t.Fatal(err)
	}
	block, notice := card.Activity[len(card.Activity)-2], last(card)
	if card.Status != "blocked" || card.ReviewRounds != 2 || card.Pick != nil || block.Kind != "block" || block.To != "blocked" ||
		block.Text != "again" || notice.Kind != "block" || notice.Actor != core.System || notice.To != "" || !strings.Contains(notice.Text, "2 of 2") ||
		!strings.Contains(notice.Text, "blocked.max_review_rounds") {
		t.Fatalf("round 2: card = %+v, events = %+v, %+v", card, block, notice)
	}

	card, err = s.Unblock(ctx, ka(3), "processing", "go on", human)
	if err != nil {
		t.Fatal(err)
	}
	if card.ReviewRounds != 0 || card.VerifyFailures != 0 {
		t.Fatalf("unblock kept counters: %+v", card)
	}
}

func TestRequestChangesAndFailCountApart(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	setStatus(t, s, ka(3), "verifying")

	for i := 1; i <= 2; i++ {
		card, err := s.FailVerify(ctx, ka(3), fmt.Sprintf("fail %d", i), claude)
		if err != nil {
			t.Fatal(err)
		}
		if card.ReviewRounds != 0 || card.VerifyFailures != i {
			t.Fatalf("fail %d: %+v", i, card)
		}
		if _, err := s.SetStatus(ctx, ka(3), "verifying", "retry", claude); err != nil {
			t.Fatal(err)
		}
	}
	// Two failures and two review rounds stay under each default limit of 3.
	for i := 1; i <= 2; i++ {
		card, err := s.RequestChanges(ctx, ka(3), fmt.Sprintf("review %d", i), claude)
		if err != nil {
			t.Fatal(err)
		}
		if card.Status != "processing" || card.ReviewRounds != i || card.VerifyFailures != 2 {
			t.Fatalf("review %d: %+v", i, card)
		}
		if _, err := s.SetStatus(ctx, ka(3), "verifying", "retry", claude); err != nil {
			t.Fatal(err)
		}
	}
	card, err := s.FailVerify(ctx, ka(3), "fail 3", claude)
	if err != nil {
		t.Fatal(err)
	}
	if card.Status != "blocked" || card.VerifyFailures != 3 || card.ReviewRounds != 2 {
		t.Fatalf("third failure: %+v", card)
	}
}

func TestRequestChangesRefusesGoals(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(2))
	doneStory2(t, s)
	_, err := s.RequestChanges(ctx, ka(2), "no", hold(t, s, ka(2), agentA))
	wantCode(t, err, core.Invalid)
	if got := getCard(t, s, ka(2)).Status; got != "verifying" {
		t.Fatalf("story status = %s, want verifying", got)
	}
}

func TestRulesWithoutReviewRoundsReadDefault(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if _, err := s.db.Exec(s.q("INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES (?, ?, 'x', 'x')"),
		repoA, `{"defaultBranch":"main","trailer":"Cardout","verify":[],"maxRetries":3}`); err != nil {
		t.Fatal(err)
	}
	r, err := s.GetRules(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	if r.MaxReviewRounds != 3 {
		t.Fatalf("MaxReviewRounds = %d, want 3", r.MaxReviewRounds)
	}
}

// TestRequestChangesLimitKeepsAFullComment: a comment at the event limit blocks the card whole,
// with the round-limit notice beside it, so every event still fits the limit an import checks.
func TestRequestChangesLimitKeepsAFullComment(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if _, _, err := s.SyncRules(ctx, repoA, []byte("version: 1\nblocked:\n  max_review_rounds: 1\n"), core.SourceAgent, agentA); err != nil {
		t.Fatal(err)
	}
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	setStatus(t, s, ka(3), "verifying")
	full := strings.Repeat("r", core.MaxEventText)
	card, err := s.RequestChanges(ctx, ka(3), full, claude)
	if err != nil {
		t.Fatal(err)
	}
	if card.Status != "blocked" || card.Activity[len(card.Activity)-2].Text != full {
		t.Fatalf("card = %s, events = %+v", card.Status, card.Activity[len(card.Activity)-2:])
	}
	for _, e := range card.Activity {
		if err := core.CheckLength(e.Text, "activity", core.MaxEventText); err != nil {
			t.Fatalf("event %s: %v", e.Kind, err)
		}
	}
}
