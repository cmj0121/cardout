package sqlstore

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func TestPickCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))

	card, err := s.PickCard(ctx, ka(3), nil, core.Actor{Kind: "agent", Name: "  claude "})
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Pick == nil || card.Pick.Agent != "claude" || card.Pick.At != e.At || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("pick = %+v, event = %+v", card.Pick, e)
	}
	if card.Status != "queued" || e.Kind != "pick" || e.Actor != agentA || card.UpdatedAt != e.At {
		t.Fatalf("card = %+v, event = %+v", card, e)
	}
	_, err = s.PickCard(ctx, ka(3), nil, agentB)
	wantCode(t, err, core.Conflict)
	_, err = s.PickCard(ctx, ka(3), nil, agentA)
	wantCode(t, err, core.Conflict)

	_, err = s.PickCard(ctx, ka(1), nil, agentA)
	wantCode(t, err, core.Forbidden)
	_, err = s.PickCard(ctx, ka(2), nil, agentA)
	wantCode(t, err, core.Forbidden)
	_, err = s.PickCard(ctx, ka(4), nil, agentA)
	wantCode(t, err, core.Forbidden)
	if err == nil || !strings.Contains(err.Error(), "queue it first") {
		t.Fatalf("initial pick err = %v", err)
	}
	if c, _ := s.GetCard(ctx, ka(4)); c.Status != "initial" || c.Pick != nil {
		t.Fatalf("refused initial pick changed the card: %+v", c)
	}
	for _, st := range []string{"merged", "closed", "blocked"} {
		setStatus(t, s, ka(4), st)
		_, err = s.PickCard(ctx, ka(4), nil, agentA)
		wantCode(t, err, core.Forbidden)
	}
	for _, st := range []string{"planning", "processing", "verifying"} {
		setStatus(t, s, ka(5), st)
		c := mustPick(t, s, ka(5), agentA)
		if c.Status != st || c.Pick == nil {
			t.Fatalf("%s: card = %+v", st, c)
		}
		if _, err := s.ReleaseCard(ctx, ka(5), "", core.Actor{Kind: "agent", Name: "claude", Token: c.PickToken}); err != nil {
			t.Fatal(err)
		}
	}

	for _, by := range []core.Actor{human, {Kind: "agent"}, {Kind: "agent", Name: " "}, {Kind: "agent", Name: strings.Repeat("a", core.MaxAgentName+1)}} {
		_, err = s.PickCard(ctx, ka(8), nil, by)
		wantCode(t, err, core.Invalid)
	}
	queue(t, s, ka(8))
	mustPick(t, s, ka(8), core.Actor{Kind: "agent", Name: strings.Repeat("é", core.MaxAgentName)})
	_, err = s.PickCard(ctx, ka(99), nil, agentA)
	wantCode(t, err, core.NotFound)
}

func TestPickMissingACBlocks(t *testing.T) {
	s := fixture(t)

	queue(t, s, ka(3))
	card := mustPick(t, s, ka(3), agentA)
	e := last(card)
	if card.Status != "blocked" || card.Pick != nil {
		t.Fatalf("card = %+v", card)
	}
	if e.Kind != "block" || e.From != "queued" || e.To != "blocked" || e.Text != "missing acceptance criteria" || e.Actor != agentA {
		t.Fatalf("event = %+v", e)
	}

	setStatus(t, s, ka(4), "planning")
	if c := mustPick(t, s, ka(4), agentA); c.Status != "planning" || c.Pick == nil {
		t.Fatalf("planning card without AC = %+v", c)
	}

	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nblocked:\n  on_missing_ac: false\n")
	queue(t, s, ka(5))
	if c := mustPick(t, s, ka(5), agentA); c.Status != "queued" || c.Pick == nil {
		t.Fatalf("on_missing_ac false = %+v", c)
	}
}

func TestHolderOnly(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	setStatus(t, s, ka(3), "verifying")

	refused := map[string]func(by core.Actor) error{
		"status":  func(by core.Actor) error { _, err := s.SetStatus(ctx, ka(3), "processing", "x", by); return err },
		"comment": func(by core.Actor) error { _, err := s.Comment(ctx, ka(3), "x", by); return err },
		"block":   func(by core.Actor) error { _, err := s.BlockCard(ctx, ka(3), "x", "", by); return err },
		"close":   func(by core.Actor) error { _, err := s.CloseCard(ctx, ka(3), "x", by); return err },
		"release": func(by core.Actor) error { _, err := s.ReleaseCard(ctx, ka(3), "", by); return err },
		"renew":   func(by core.Actor) error { _, err := s.RenewCard(ctx, ka(3), by); return err },
		"fail":    func(by core.Actor) error { _, err := s.FailVerify(ctx, ka(3), "x", by); return err },
		"pass":    func(by core.Actor) error { _, err := s.PassCard(ctx, ka(3), "x", by); return err },
		"link":    func(by core.Actor) error { _, err := s.LinkCard(ctx, ka(3), new("feat/x"), nil, by); return err },
	}
	for name, run := range refused {
		wantCode(t, run(agentB), core.Forbidden)
		if c, _ := s.GetCard(ctx, ka(3)); c.Status != "verifying" || c.Pick == nil || c.Pick.Agent != "claude" {
			t.Fatalf("%s by non-holder changed the card: %+v", name, c)
		}
	}
	_, err := s.Comment(ctx, ka(8), "x", claude)
	wantCode(t, err, core.Forbidden)

	before, _ := s.GetCard(ctx, ka(3))
	card, err := s.Comment(ctx, ka(3), "looks fine", human)
	if err != nil {
		t.Fatal(err)
	}
	if card.Pick.LeaseUntil != before.Pick.LeaseUntil {
		t.Fatalf("human comment renewed the lease: %s -> %s", before.Pick.LeaseUntil, card.Pick.LeaseUntil)
	}
	card, err = s.Comment(ctx, ka(3), " progress ", claude)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if e.Kind != "comment" || e.Text != "progress" || e.Actor != agentA || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("agent comment = %+v, pick = %+v", e, card.Pick)
	}
}

func TestLeaseExpiry(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	if _, err := s.SetStatus(ctx, ka(3), "planning", "plan", claude); err != nil {
		t.Fatal(err)
	}

	clock.advance(30 * time.Minute)
	card, err := s.GetCard(ctx, ka(3))
	if err != nil {
		t.Fatal(err)
	}
	if card.Pick != nil || card.Status != "planning" {
		t.Fatalf("expired card = %+v", card)
	}
	list, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if list[2].Key != ka(3) || list[2].Pick != nil {
		t.Fatalf("listed = %+v", list[2])
	}
	_, err = s.SetStatus(ctx, ka(3), "processing", "late", claude)
	wantCode(t, err, core.Forbidden)
	if _, err := s.Comment(ctx, ka(3), "ping", human); err != nil {
		t.Fatal(err)
	}
	var agent sql.NullString
	if err := s.db.QueryRow(s.q("SELECT pick_agent FROM cards WHERE key = ?"), ka(3)).Scan(&agent); err != nil || agent.Valid {
		t.Fatalf("pick_agent after write = %v, %v", agent, err)
	}

	if c := mustPick(t, s, ka(3), agentB); c.Pick.Agent != "codex" || c.Status != "planning" {
		t.Fatalf("repick = %+v", c)
	}
}
