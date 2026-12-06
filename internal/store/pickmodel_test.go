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

func TestModelMatches(t *testing.T) {
	for _, tc := range []struct {
		model    *string
		reported string
		want     bool
	}{
		{nil, "", true},
		{nil, "anything", true},
		{new("opus"), "", false},
		{new("opus"), "claude-opus-5-5", true},
		{new("opus-5"), "claude-opus-5-5[1m]", true},
		{new("Opus"), " CLAUDE-OPUS-5-5 ", true},
		{new("claude-opus-5-5"), "claude-opus-5-5", true},
		{new("opus-5-5"), "claude-opus-5", false},
		{new("opus-5"), "claude-5-opus", false},
		{new("gpt-5"), "gpt-5-mini", true},
		{new("gpt-5-mini"), "gpt-5", false},
		{new("o3"), "o3-mini", true},
		{new("o3-mini"), "o3", false},
		{new("gpt-5"), "gpt-5.1", false},
		{new("gpt-5.1"), "openai/gpt-5.1-codex", true},
		{new("codex"), "gpt-5-codex", true},
		{new("grok-4"), "xai:grok-4@latest", true},
		{new("grok-4"), "grok-40", false},
		{new("sonnet"), "claude-opus-5-5", false},
		{new("1m"), "claude-opus-5-5[1m]", true},
	} {
		if got := ModelMatches(tc.model, tc.reported); got != tc.want {
			t.Errorf("ModelMatches(%q, %q) = %v, want %v", deref(tc.model), tc.reported, got, tc.want)
		}
	}
}

// forModel sets key's agent and model, gives it acceptance criteria and queues it.
func forModel(t *testing.T, s *SQL, key string, agent, model *string) {
	t.Helper()
	if _, err := s.UpdateCard(context.Background(), key, CardPatch{SetAgent: true, Agent: agent, SetModel: true, Model: model}, human); err != nil {
		t.Fatal(err)
	}
	giveAC(t, s, key)
	queue(t, s, key)
}

func TestPickRefusesOtherModels(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	forModel(t, s, ka(3), nil, new("opus"))

	for _, reported := range []*string{nil, new(""), new("claude-sonnet-4-5"), new("opusx-5")} {
		_, err := s.PickCard(ctx, ka(3), reported, agentA)
		wantCode(t, err, Forbidden)
		if err == nil || err.Error() != ka(3)+" is for model opus" {
			t.Fatalf("pick reporting %q err = %v", deref(reported), err)
		}
	}
	if c, _ := s.GetCard(ctx, ka(3)); c.Pick != nil {
		t.Fatalf("a refused pick held the card: %+v", c.Pick)
	}
	c, _ := holdModel(t, s, ka(3), "claude-opus-5-5[1m]", agentA)
	if c.Pick == nil || *c.Pick.Model != "claude-opus-5-5[1m]" {
		t.Fatalf("matching pick = %+v", c.Pick)
	}
}

func TestPickWithoutCardModel(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	for k, reported := range map[string]*string{ka(3): nil, ka(5): new("gpt-5")} {
		forModel(t, s, k, nil, nil)
		c, err := s.PickCard(ctx, k, reported, agentA)
		if err != nil {
			t.Fatalf("%s pick reporting %q: %v", k, deref(reported), err)
		}
		if c.Pick == nil || c.Pick.Agent != agentA.Name {
			t.Fatalf("%s pick = %+v", k, c.Pick)
		}
	}
}

func TestPickModelForOtherAgents(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	codex := Actor{Kind: "agent", Name: "codex-1"}
	grok := Actor{Kind: "agent", Name: "grok-a1b2-3"}
	forModel(t, s, ka(3), new("codex"), new("gpt-5-codex"))
	forModel(t, s, ka(5), new("grok"), new("grok-4"))

	for _, tc := range []struct {
		key      string
		by       Actor
		reported string
		want     string
	}{
		{ka(3), agentA, "gpt-5-codex", ka(3) + " is for codex agents"},
		{ka(3), codex, "gpt-5", ka(3) + " is for model gpt-5-codex"},
		{ka(3), codex, "gpt-5-codex-mini", ""},
		{ka(5), codex, "grok-4", ka(5) + " is for grok agents"},
		{ka(5), grok, "grok-3", ka(5) + " is for model grok-4"},
		{ka(5), grok, "xai/grok-4", ""},
	} {
		c, err := s.PickCard(ctx, tc.key, &tc.reported, tc.by)
		if tc.want == "" {
			if err != nil || c.Pick == nil || c.Pick.Agent != tc.by.Name || *c.Pick.Model != tc.reported {
				t.Fatalf("%s by %s on %s = %+v, %v", tc.key, tc.by.Name, tc.reported, c.Pick, err)
			}
			continue
		}
		wantCode(t, err, Forbidden)
		if err == nil || err.Error() != tc.want {
			t.Fatalf("%s by %s on %s err = %v, want %q", tc.key, tc.by.Name, tc.reported, err, tc.want)
		}
	}
}
