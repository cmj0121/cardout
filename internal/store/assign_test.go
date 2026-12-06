package store

import (
	"context"
	"strings"
	"testing"
)

func wantAssign(t *testing.T, c Card, agent, model string) {
	t.Helper()
	got := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	if got(c.Agent) != agent || got(c.Model) != model || (agent == "") != (c.Agent == nil) || (model == "") != (c.Model == nil) {
		t.Fatalf("%s agent, model = %v, %v; want %q, %q", c.Key, c.Agent, c.Model, agent, model)
	}
}

func TestCardAgentModelStored(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()

	old, err := s.GetCard(ctx, ka(3))
	if err != nil {
		t.Fatal(err)
	}
	wantAssign(t, old, "", "")

	c := mustCreate(t, s, NewCard{Repo: repoA, Type: "task", Subject: "for codex", Agent: new(" Codex "), Model: new(" gpt-5.1-codex ")})
	wantAssign(t, c, "codex", "gpt-5.1-codex")
	blank := mustCreate(t, s, NewCard{Repo: repoA, Type: "task", Subject: "blank", Agent: new("  "), Model: new("")})
	wantAssign(t, blank, "", "")

	listed, err := s.ListCards(ctx, CardFilter{Repo: repoA, Query: "for codex"})
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListCards = %v, %v", listed, err)
	}
	wantAssign(t, listed[0], "codex", "gpt-5.1-codex")

	edited, err := s.UpdateCard(ctx, ka(3), CardPatch{SetAgent: true, Agent: new("claude"), SetModel: true, Model: new("claude-opus-4-6[1m]")}, human)
	if err != nil {
		t.Fatal(err)
	}
	wantAssign(t, edited, "claude", "claude-opus-4-6[1m]")
	n := len(edited.Activity)
	if edited.Activity[n-2].Text != "Agent set to claude" || edited.Activity[n-1].Text != "Model set to claude-opus-4-6[1m]" {
		t.Fatalf("edit events = %+v", edited.Activity[n-2:])
	}
	same, err := s.UpdateCard(ctx, ka(3), CardPatch{SetAgent: true, Agent: new("CLAUDE")}, human)
	if err != nil || len(same.Activity) != n {
		t.Fatalf("unchanged agent logged an edit: %v, %d events", err, len(same.Activity))
	}
	cleared, err := s.UpdateCard(ctx, ka(3), CardPatch{SetAgent: true, SetModel: true, Model: new(" ")}, human)
	if err != nil {
		t.Fatal(err)
	}
	wantAssign(t, cleared, "", "")
	if last(cleared).Text != "Model cleared" {
		t.Fatalf("clear event = %+v", last(cleared))
	}
	kept, err := s.UpdateCard(ctx, c.Key, CardPatch{Subject: new("for codex, renamed")}, human)
	if err != nil {
		t.Fatal(err)
	}
	wantAssign(t, kept, "codex", "gpt-5.1-codex")
}

func TestCardAgentModelValidation(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	for _, a := range []string{"1claude", "-codex", "co dex", "codex_1", "claude*", "ünicode", strings.Repeat("a", MaxCardAgent+1)} {
		_, err := s.CreateCard(ctx, NewCard{Repo: repoA, Type: "task", Subject: "x", Agent: new(a)}, human)
		wantCode(t, err, Invalid)
		_, err = s.UpdateCard(ctx, ka(3), CardPatch{SetAgent: true, Agent: new(a)}, human)
		wantCode(t, err, Invalid)
		if err == nil || !strings.HasPrefix(err.Error(), "agent") {
			t.Fatalf("agent %q err = %v", a, err)
		}
	}
	for _, m := range []string{"-opus", ".sonnet", "opus 4", "opus;rm", "a\nb", strings.Repeat("m", MaxModel+1)} {
		_, err := s.CreateCard(ctx, NewCard{Repo: repoA, Type: "task", Subject: "x", Model: new(m)}, human)
		wantCode(t, err, Invalid)
		_, err = s.UpdateCard(ctx, ka(3), CardPatch{SetModel: true, Model: new(m)}, human)
		wantCode(t, err, Invalid)
		if err == nil || !strings.HasPrefix(err.Error(), "model") {
			t.Fatalf("model %q err = %v", m, err)
		}
	}
	for _, m := range []string{"opus", "haiku", "us.anthropic.claude-sonnet-4-5-20250929-v1:0", "openai/gpt-5", "claude@v2", strings.Repeat("m", MaxModel)} {
		mustCreate(t, s, NewCard{Repo: repoA, Type: "task", Subject: "ok", Model: new(m)})
	}
	mustCreate(t, s, NewCard{Repo: repoA, Type: "task", Subject: "ok", Agent: new(strings.Repeat("a", MaxCardAgent))})

	_, err := s.CreateTree(ctx, repoA, nil, NewTree{Type: "story", Subject: "s", Children: []NewTree{{Type: "task", Subject: "t", Agent: new("bad agent")}}}, agentA)
	wantCode(t, err, Invalid)
}

func TestCreateTreeAgentModel(t *testing.T) {
	s := fixture(t)
	node, err := s.CreateTree(context.Background(), repoA, nil, NewTree{
		Type: "story", Subject: "s",
		Children: []NewTree{
			{Type: "task", Subject: "for grok", Agent: new("grok"), Model: new("grok-4")},
			{Type: "task", Subject: "anyone"},
		},
	}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	wantAssign(t, node.Card, "", "")
	wantAssign(t, node.Children[0].Card, "grok", "grok-4")
	wantAssign(t, node.Children[1].Card, "", "")
}

func TestPickRefusesOtherAgents(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	if _, err := s.UpdateCard(ctx, ka(3), CardPatch{SetAgent: true, Agent: new("codex")}, human); err != nil {
		t.Fatal(err)
	}
	queue(t, s, ka(3))

	for _, name := range []string{"claude", "claude-q5h8d-6", "grok-codex", "cod"} {
		_, err := s.PickCard(ctx, ka(3), nil, Actor{Kind: "agent", Name: name})
		wantCode(t, err, Forbidden)
		if err == nil || err.Error() != ka(3)+" is for codex agents" {
			t.Fatalf("%s pick err = %v", name, err)
		}
	}
	if c, _ := s.GetCard(ctx, ka(3)); c.Pick != nil || len(c.Activity) == 0 || last(c).Kind == "pick" {
		t.Fatalf("refused pick changed the card: %+v", c)
	}
	c := mustPick(t, s, ka(3), Actor{Kind: "agent", Name: "Codex-a1-2"})
	if c.Pick == nil || c.Pick.Agent != "Codex-a1-2" {
		t.Fatalf("pick = %+v", c.Pick)
	}

	giveAC(t, s, ka(4))
	queue(t, s, ka(4))
	mustPick(t, s, ka(4), agentA)
}

func TestAgentMatches(t *testing.T) {
	for _, tc := range []struct {
		agent *string
		name  string
		want  bool
	}{
		{nil, "anyone", true},
		{new("claude"), "claude", true},
		{new("claude"), "claude-q5h8d-6", true},
		{new("claude"), " Claude-1 ", true},
		{new("claude"), "codex-1", false},
		{new("claude-q5h8d"), "claude-q5h8d-6", true},
		{new("claude-q5h8d"), "claude-other-1", false},
	} {
		if got := AgentMatches(tc.agent, tc.name); got != tc.want {
			t.Errorf("AgentMatches(%v, %q) = %v, want %v", tc.agent, tc.name, got, tc.want)
		}
	}
}
