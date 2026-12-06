package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// pickModel reads key's stored pick_model.
func pickModel(t *testing.T, s *SQL, key string) sql.NullString {
	t.Helper()
	var m sql.NullString
	if err := s.db.QueryRow(s.q("SELECT pick_model FROM cards WHERE key = ?"), key).Scan(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

// holdModel picks key as by reporting model and returns by carrying its pick token.
func holdModel(t *testing.T, s *SQL, key, model string, by Actor) (Card, Actor) {
	t.Helper()
	c, err := s.PickCard(context.Background(), key, &model, by)
	if err != nil {
		t.Fatalf("PickCard %s: %v", key, err)
	}
	by.Token = c.PickToken
	return c, by
}

func TestPickRecordsModel(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))

	c, _ := holdModel(t, s, ka(3), "  claude-opus-4-5 ", agentA)
	if c.Pick == nil || c.Pick.Model == nil || *c.Pick.Model != "claude-opus-4-5" {
		t.Fatalf("picked card pick = %+v, want model claude-opus-4-5", c.Pick)
	}
	if m := pickModel(t, s, ka(3)); !m.Valid || m.String != "claude-opus-4-5" {
		t.Fatalf("stored pick_model = %v", m)
	}
	read, err := s.GetCard(ctx, ka(3))
	if err != nil {
		t.Fatal(err)
	}
	if read.Pick == nil || read.Pick.Model == nil || *read.Pick.Model != "claude-opus-4-5" {
		t.Fatalf("read card pick = %+v", read.Pick)
	}
	last := read.Activity[len(read.Activity)-1]
	if last.Kind != "pick" || last.Text != "Picked (model claude-opus-4-5)" {
		t.Fatalf("pick event = %+v", last)
	}
}

func TestPickWithoutModel(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	for _, k := range []string{ka(3), ka(5)} {
		giveAC(t, s, k)
		queue(t, s, k)
	}
	blank := "   "
	for k, model := range map[string]*string{ka(3): nil, ka(5): &blank} {
		c, err := s.PickCard(ctx, k, model, agentA)
		if err != nil {
			t.Fatal(err)
		}
		if c.Pick == nil || c.Pick.Model != nil {
			t.Fatalf("%s pick = %+v, want no model", k, c.Pick)
		}
		if last := c.Activity[len(c.Activity)-1]; last.Text != "Picked" {
			t.Fatalf("%s pick event = %+v", k, last)
		}
		if m := pickModel(t, s, k); m.Valid {
			t.Fatalf("%s stored pick_model = %v, want NULL", k, m)
		}
	}
}

func TestPickRejectsBadModel(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	for _, bad := range []string{"-opus", "opus 4", "opus;drop"} {
		_, err := s.PickCard(ctx, ka(3), &bad, agentA)
		wantCode(t, err, Invalid)
	}
	if c, _ := s.GetCard(ctx, ka(3)); c.Pick != nil {
		t.Fatalf("a refused pick held the card: %+v", c.Pick)
	}
}

func TestPickEndClearsModel(t *testing.T) {
	ctx := context.Background()
	ends := map[string]func(t *testing.T, s *SQL, by Actor) error{
		"release": func(_ *testing.T, s *SQL, by Actor) error { _, err := s.ReleaseCard(ctx, ka(3), "", by); return err },
		"block": func(_ *testing.T, s *SQL, by Actor) error {
			_, err := s.BlockCard(ctx, ka(3), "stuck", "", by)
			return err
		},
		"close": func(_ *testing.T, s *SQL, by Actor) error { _, err := s.CloseCard(ctx, ka(3), "dup", by); return err },
		"merge": func(t *testing.T, s *SQL, by Actor) error {
			setStatus(t, s, ka(3), "verifying")
			if _, err := s.PassCard(ctx, ka(3), "green", by); err != nil {
				return err
			}
			_, err := s.MergeReport(ctx, repoA, []string{ka(3)}, []string{ka(3)}, System)
			return err
		},
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			s := fixture(t)
			giveAC(t, s, ka(3))
			queue(t, s, ka(3))
			_, by := holdModel(t, s, ka(3), "claude-opus-4-5", agentA)
			if err := end(t, s, by); err != nil {
				t.Fatal(err)
			}
			if m := pickModel(t, s, ka(3)); m.Valid {
				t.Fatalf("pick_model kept after %s: %v", name, m)
			}
		})
	}
}

func TestPickModelClearedAfterLeaseExpiry(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	holdModel(t, s, ka(3), "claude-opus-4-5", agentA)

	clock.advance(30 * time.Minute)
	if _, err := s.Comment(ctx, ka(3), "ping", human); err != nil {
		t.Fatal(err)
	}
	if m := pickModel(t, s, ka(3)); m.Valid {
		t.Fatalf("pick_model kept after the lease expired: %v", m)
	}
	c, err := s.PickCard(ctx, ka(3), nil, agentB)
	if err != nil {
		t.Fatal(err)
	}
	if c.Pick == nil || c.Pick.Agent != agentB.Name || c.Pick.Model != nil {
		t.Fatalf("repick after expiry = %+v, want %s without a model", c.Pick, agentB.Name)
	}
}
