package sqlstore

import (
	"bytes"
	"context"
	"database/sql"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

// ownSteps sets every kind of field: a pair, skills, and no skills.
func ownSteps() *core.Steps {
	return &core.Steps{
		Plan:    &core.StepSetting{Model: new("opus"), Skills: &[]string{"wisdom:architecture"}},
		Process: &core.StepSetting{Agent: new("codex"), Model: new("gpt-5"), Skills: &[]string{}},
	}
}

const ownStepsText = "plan (opus; wisdom:architecture), process (codex gpt-5; no skills)"

// stepRules gives every step of a repository an agent, a model or skills.
const stepRules = `version: 1
agents:
  skills: [wisdom:code]
  steps:
    plan:
      model: opus
    process:
      model: sonnet
      skills: [wisdom:code, wisdom:commit]
    verify:
      agent: codex
      skills: [wisdom:review]
`

func wantSteps(t *testing.T, c core.Card, want *core.Steps) {
	t.Helper()
	if !reflect.DeepEqual(c.Steps, want) {
		t.Fatalf("%s steps = %s, want %s", c.Key, c.Steps.Text(), want.Text())
	}
}

// wantStep fails unless c is in the step called name, for agent and model as source says.
func wantStep(t *testing.T, c core.Card, name, agent, model, source string, skills ...string) {
	t.Helper()
	if c.Step == nil {
		t.Fatalf("%s (%s) is in no step, want %s", c.Key, c.Status, name)
	}
	if s := c.Step; s.Name != name || core.Deref(s.Agent) != agent || core.Deref(s.Model) != model || s.Source != source || !slices.Equal(s.Skills, skills) {
		t.Fatalf("%s step = %+v (agent %q, model %q), want %s for %q %q from %q with %v",
			c.Key, *s, core.Deref(s.Agent), core.Deref(s.Model), name, agent, model, source, skills)
	}
}

func setSteps(t *testing.T, s *SQL, key string, steps *core.Steps) core.Card {
	t.Helper()
	c, err := s.UpdateCard(context.Background(), key, core.CardPatch{SetSteps: true, Steps: steps}, human)
	if err != nil {
		t.Fatalf("set the steps of %s: %v", key, err)
	}
	return c
}

func TestCardStepsStored(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	wantSteps(t, getCard(t, s, ka(3)), nil)

	c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "stepped", Steps: &core.Steps{
		Plan:    &core.StepSetting{Agent: new(" "), Model: new(" opus "), Skills: &[]string{"wisdom:architecture"}},
		Process: &core.StepSetting{Agent: new("Codex"), Model: new("gpt-5"), Skills: &[]string{}},
		Verify:  &core.StepSetting{},
	}})
	wantSteps(t, c, ownSteps())
	wantSteps(t, mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "blank", Steps: &core.Steps{Plan: &core.StepSetting{}}}), nil)

	edited := setSteps(t, s, ka(3), ownSteps())
	wantSteps(t, edited, ownSteps())
	if last(edited).Kind != "edit" || last(edited).Text != "Steps set to "+ownStepsText {
		t.Fatalf("edit event = %+v", last(edited))
	}
	if same := setSteps(t, s, ka(3), ownSteps()); len(same.Activity) != len(edited.Activity) || same.UpdatedAt != edited.UpdatedAt {
		t.Fatalf("equal steps changed the card: %+v", last(same))
	}
	kept, err := s.UpdateCard(ctx, ka(3), core.CardPatch{Subject: new("renamed")}, human)
	if err != nil {
		t.Fatal(err)
	}
	wantSteps(t, kept, ownSteps())
	verify := &core.Steps{Verify: &core.StepSetting{Agent: new("grok")}}
	wantSteps(t, setSteps(t, s, ka(3), verify), verify) // all of them, not only the one named

	cleared := setSteps(t, s, ka(3), nil)
	wantSteps(t, cleared, nil)
	if last(cleared).Text != "Steps cleared" {
		t.Fatalf("clear event = %+v", last(cleared))
	}
	if again := setSteps(t, s, ka(3), &core.Steps{}); len(again.Activity) != len(cleared.Activity) {
		t.Fatalf("clearing no steps logged %+v", last(again))
	}
	if n := dumpRows(t, s.db, "SELECT COUNT(*) FROM cards WHERE steps IS NOT NULL"); n[0] != "[1]" {
		t.Fatalf("rows with steps = %v, want only the created card's", n)
	}
}

func TestCardStepsValidation(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	bad := &core.Steps{Verify: &core.StepSetting{Agent: new("bad agent")}}
	const want = "steps.verify.agent must start with a letter and hold only letters, digits and -"
	_, create := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "x", Steps: bad}, human)
	_, tree := s.CreateTree(ctx, repoA, nil, core.NewTree{Type: "story", Subject: "s", Children: []core.NewTree{{Type: "task", Subject: "t", Steps: bad}}}, agentA)
	_, patch := s.UpdateCard(ctx, ka(3), core.CardPatch{SetSteps: true, Steps: bad}, human)
	for what, err := range map[string]error{"create": create, "tree": tree, "patch": patch} {
		if core.CodeOf(err) != core.Invalid || err.Error() != want {
			t.Errorf("%s err = %v, want %q", what, err, want)
		}
	}
}

func TestCreateTreeSteps(t *testing.T) {
	s := fixture(t)
	node, err := s.CreateTree(context.Background(), repoA, nil, core.NewTree{
		Type: "story", Subject: "s", Steps: ownSteps(),
		Children: []core.NewTree{{Type: "task", Subject: "t", Steps: ownSteps()}, {Type: "task", Subject: "plain"}},
	}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	wantSteps(t, node.Card, ownSteps())
	wantSteps(t, node.Children[0].Card, ownSteps())
	wantSteps(t, node.Children[1].Card, nil)
}

// TestFiledStepsLogged: a card filed with steps, alone or in a tree, logs them after its created event;
// one filed without, or with steps that set nothing, logs only created.
func TestFiledStepsLogged(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	set := "edit Steps set to " + ownStepsText
	want := func(key string, texts ...string) {
		t.Helper()
		var got []string
		for _, e := range getCard(t, s, key).Activity {
			got = append(got, e.Kind+" "+e.Text)
			if e.Actor != agentA {
				t.Errorf("%s %s by %+v, want the filer", key, e.Kind, e.Actor)
			}
		}
		if !slices.Equal(got, texts) {
			t.Errorf("%s activity = %q, want %q", key, got, texts)
		}
	}
	file := func(in core.NewCard) string {
		t.Helper()
		in.Repo, in.Type, in.Subject = repoA, "task", "filed"
		c, err := s.CreateCard(ctx, in, agentA)
		if err != nil {
			t.Fatal(err)
		}
		return c.Key
	}
	want(file(core.NewCard{Steps: ownSteps(), DependsOn: []string{ka(3)}}), "created Created task", set, "link Depends on "+ka(3))
	want(file(core.NewCard{Steps: &core.Steps{Plan: &core.StepSetting{}}}), "created Created task")

	tree := core.NewTree{Type: "story", Subject: "s", Steps: ownSteps(),
		Children: []core.NewTree{{Type: "task", Subject: "t", Steps: ownSteps()}, {Type: "task", Subject: "plain"}}}
	node, err := s.CreateTree(ctx, repoA, nil, tree, agentA)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := s.FileTrees(ctx, repoA, nil, []core.NewTree{tree}, false, agentA)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range append(nodes, node) {
		want(n.Card.Key, "created Created story", set)
		want(n.Children[0].Card.Key, "created Created task", set)
		want(n.Children[1].Card.Key, "created Created task")
	}
}

// TestCardStepsKept: neither a conversion nor the end of a routine round touches a card's steps.
func TestCardStepsKept(t *testing.T) {
	s := fixture(t)
	setSteps(t, s, ka(4), ownSteps())
	convertOK(t, s, ka(4), core.Convert{Type: "bug"})
	c := getCard(t, s, ka(4))
	if c.Type != "bug" {
		t.Fatalf("converted = %+v", c)
	}
	wantSteps(t, c, ownSteps())

	markRoutine(t, s, ka(3))
	process := &core.Steps{Process: &core.StepSetting{Skills: &[]string{"wisdom:code"}}}
	setSteps(t, s, ka(3), process)
	if c = passed(t, s, ka(3)); c.Round != 1 || c.Status != "initial" {
		t.Fatalf("round = %+v", c)
	}
	wantSteps(t, c, process)
}

func TestBoardSteps(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	export := func(s *SQL) string {
		t.Helper()
		b, err := s.ExportBoard(ctx)
		if err != nil {
			t.Fatal(err)
		}
		b.ExportedAt = "2026-01-02T03:04:05.000Z"
		var buf bytes.Buffer
		if err := core.WriteBoard(&buf, b); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	load := func(text string) *SQL {
		t.Helper()
		b, err := core.ReadBoard(strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		dst := openStore(t)
		if _, err := dst.ImportBoard(ctx, b, core.OnConflictRefuse); err != nil {
			t.Fatal(err)
		}
		return dst
	}

	plain := export(s)
	if strings.Contains(plain, `"steps"`) || strings.Contains(plain, `"step"`) {
		t.Fatal("a board without steps names them")
	}
	wantSteps(t, getCard(t, load(plain), ka(3)), nil)

	setSteps(t, s, ka(3), ownSteps())
	text := export(s)
	if strings.Contains(text, `"step"`) {
		t.Fatal("the derived step was exported")
	}
	dst := load(text)
	wantSteps(t, getCard(t, dst, ka(3)), ownSteps())
	if got := export(dst); got != text {
		t.Fatalf("round trip\n got %s\nwant %s", got, text)
	}
}

// TestMigrationCardSteps: going down past version 42 drops the steps and nothing else, and up again
// works.
func TestMigrationCardSteps(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg)
	addRepo(t, s, repoA, "cmj/cardout")
	c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "t", Model: new("opus"), Steps: ownSteps()})
	s.Close()
	if v, err := MigrateDownTo(ctx, cfg, 41); err != nil || v != 41 {
		t.Fatalf("MigrateDownTo = %d, %v", v, err)
	}
	db, _ := providerOn(t, cfg)
	if _, err := db.Exec("SELECT steps FROM cards"); err == nil {
		t.Fatal("steps survived the down migration")
	}
	s = openConfig(t, cfg)
	c.Steps = nil
	if got := getCard(t, s, c.Key); !reflect.DeepEqual(got, c) {
		t.Fatalf("after down and up = %+v, want %+v", got, c)
	}
	wantSteps(t, setSteps(t, s, c.Key, ownSteps()), ownSteps())
}

// TestCardStepOnEveryRead: each read resolves the step from the card's status, a goal's derived one
// included, and the rules in force.
func TestCardStepOnEveryRead(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	c := getCard(t, s, ka(3))
	wantStep(t, c, core.StepPlan, "", "", "")
	if c.Step.Skills == nil || c.Step.Enforced {
		t.Fatalf("step with nothing configured = %+v", c.Step)
	}
	syncRules(t, s, stepRules)
	wantStep(t, getCard(t, s, ka(3)), core.StepPlan, "", "opus", core.PairFromRules, "wisdom:code")
	syncRules(t, s, strings.Replace(stepRules, "opus", "haiku", 1))
	wantStep(t, getCard(t, s, ka(3)), core.StepPlan, "", "haiku", core.PairFromRules, "wisdom:code")
	syncRules(t, s, stepRules)

	setSteps(t, s, ka(3), &core.Steps{Plan: &core.StepSetting{Agent: new("claude"), Skills: &[]string{"wisdom:plan"}}})
	check := func(what string, c core.Card) {
		t.Helper()
		t.Log(what)
		wantStep(t, c, core.StepPlan, "claude", "", core.PairFromStep, "wisdom:plan")
	}
	find := func(cards []core.Card, key string) core.Card {
		t.Helper()
		i := slices.IndexFunc(cards, func(c core.Card) bool { return c.Key == key })
		if i < 0 {
			t.Fatalf("%s is not in %v", key, keys(cards))
		}
		return cards[i]
	}
	cards, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	check("list", find(cards, ka(3)))
	if c := find(cards, ka(4)); c.Step != nil { // initial
		t.Fatalf("%s step = %+v, want none", c.Key, c.Step)
	}
	page, err := s.ListCardsPage(ctx, core.CardFilter{Repo: repoA, Status: []string{"queued"}, Type: []string{"task"}}, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	check("page", find(page.Cards, ka(3)))
	node, err := s.Tree(ctx, ka(2))
	if err != nil {
		t.Fatal(err)
	}
	check("tree", node.Children[0].Card)
	check("pick", mustPick(t, s, ka(3), agentA))

	// a goal follows its cards: in no step while they are planned, then in theirs
	if c := getCard(t, s, ka(2)); c.Step != nil {
		t.Fatalf("derived %s goal step = %+v, want none", c.Status, c.Step)
	}
	doneStory2(t, s)
	above, err := s.Ancestors(ctx, ka(3))
	if err != nil {
		t.Fatal(err)
	}
	wantStep(t, find(above, ka(2)), core.StepVerify, "codex", "", core.PairFromRules, "wisdom:code")
}

// rulesReads counts the reads of a repository's rules through a querier.
type rulesReads struct {
	querier
	n int
}

func (r *rulesReads) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if strings.Contains(query, "FROM repo_rules") {
		r.n++
	}
	return r.querier.QueryRowContext(ctx, query, args...)
}

// TestLoadReadsRulesOnce: the leases and the steps of a load share one rules read per repository,
// and a load that needs none reads none.
func TestLoadReadsRulesOnce(t *testing.T) {
	s := fixture(t)
	q := &rulesReads{querier: s.db}
	for _, tc := range []struct {
		status string
		want   int
	}{{"initial", 0}, {"processing", 1}} {
		for _, id := range []int{3, 4, 5} {
			setStatus(t, s, ka(id), tc.status)
			if tc.want > 0 {
				setPick(t, s, ka(id))
			}
		}
		q.n = 0
		if _, err := s.ranked(context.Background(), q, repoA); err != nil {
			t.Fatal(err)
		}
		if q.n != tc.want {
			t.Errorf("%s cards read the rules %d times, want %d", tc.status, q.n, tc.want)
		}
	}
}

// heldIn queues key, puts it in status and picks it as by on model, "" for none reported.
func heldIn(t *testing.T, s *SQL, key, status, model string, by core.Actor) core.Actor {
	t.Helper()
	giveAC(t, s, key)
	queue(t, s, key)
	setStatus(t, s, key, status)
	_, by = holdModel(t, s, key, model, by)
	return by
}

func link(t *testing.T, s *SQL, key string, by core.Actor) {
	t.Helper()
	if _, err := s.LinkCard(context.Background(), key, new("feat/x"), nil, by); err != nil {
		t.Fatal(err)
	}
}

// wantRefused fails unless do is refused with code and text and leaves key and its activity as they were.
func wantRefused(t *testing.T, s *SQL, key string, code core.Code, text string, do func() error) {
	t.Helper()
	before := getCard(t, s, key)
	err := do()
	if core.CodeOf(err) != code || err.Error() != text {
		t.Fatalf("err = %v (%s), want %s %q", err, core.CodeOf(err), code, text)
	}
	if after := getCard(t, s, key); !reflect.DeepEqual(after, before) {
		t.Fatalf("the refusal changed the card\n got %+v\nwant %+v", after, before)
	}
}

func TestPickByStep(t *testing.T) {
	ctx := context.Background()
	ownVerify := &core.Steps{Verify: &core.StepSetting{Agent: new("grok"), Model: new("grok-4")}}
	for _, tc := range []struct {
		name, status, rules string
		card                core.CardPatch
		passed              bool
		by                  core.Actor
		model, want         string // want is the refusal after the key, "" when the pick is taken
	}{
		{name: "queued, no model", status: "queued", rules: stepRules, by: agentA, want: " is for model opus in its plan step"},
		{name: "queued, right model", status: "queued", rules: stepRules, by: agentA, model: "claude-opus-5-5"},
		{name: "planning, wrong model", status: "planning", rules: stepRules, by: agentA, model: "claude-sonnet-5", want: " is for model opus in its plan step"},
		{name: "processing, wrong model", status: "processing", rules: stepRules, by: agentA, model: "claude-opus-5-5", want: " is for model sonnet in its process step"},
		{name: "processing, right model", status: "processing", rules: stepRules, by: agentB, model: "claude-sonnet-5"},
		{name: "verifying, wrong agent", status: "verifying", rules: stepRules, by: agentA, model: "claude-opus-5-5", want: " is for codex agents in its verify step"},
		{name: "verifying, right agent", status: "verifying", rules: stepRules, by: agentB},
		{name: "own step, wrong agent", status: "verifying", rules: stepRules, card: core.CardPatch{SetSteps: true, Steps: ownVerify}, by: agentB, want: " is for grok agents in its verify step"},
		{name: "own step, wrong model", status: "verifying", rules: stepRules, card: core.CardPatch{SetSteps: true, Steps: ownVerify},
			by: core.Actor{Kind: "agent", Name: "grok-1"}, model: "grok-3", want: " is for model grok-4 in its verify step"},
		{name: "card's agent before the rules", status: "verifying", rules: stepRules, card: core.CardPatch{SetAgent: true, Agent: new("claude")}, by: agentB, want: " is for claude agents"},
		{name: "card's model before the rules", status: "processing", rules: stepRules, card: core.CardPatch{SetModel: true, Model: new("opus")}, by: agentA, model: "claude-sonnet-5", want: " is for model opus"},
		{name: "own step before the card's agent", status: "verifying", rules: "version: 1\n",
			card: core.CardPatch{SetAgent: true, Agent: new("claude"), SetSteps: true, Steps: &core.Steps{Verify: &core.StepSetting{Agent: new("codex")}}}, by: agentB},
		{name: "passed, no step", status: "verifying", rules: stepRules, passed: true, by: agentA},
		{name: "passed, card's agent", status: "verifying", rules: stepRules, passed: true, card: core.CardPatch{SetAgent: true, Agent: new("codex")}, by: agentA, want: " is for codex agents"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			syncRules(t, s, tc.rules)
			if _, err := s.UpdateCard(ctx, ka(3), tc.card, human); err != nil {
				t.Fatal(err)
			}
			giveAC(t, s, ka(3))
			queue(t, s, ka(3))
			setStatus(t, s, ka(3), tc.status)
			if tc.passed {
				markPassed(t, s, ka(3))
			}
			if tc.want == "" {
				holdModel(t, s, ka(3), tc.model, tc.by)
				return
			}
			wantRefused(t, s, ka(3), core.Forbidden, ka(3)+tc.want, func() error {
				_, err := s.PickCard(ctx, ka(3), &tc.model, tc.by)
				return err
			})
		})
	}
}

// markPassed stores a pass on a verifying card.
func markPassed(t *testing.T, s *SQL, key string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE cards SET passed_at = updated_at, merge_due_at = updated_at WHERE key = ?"), key); err != nil {
		t.Fatal(err)
	}
}

// holderMoves are the moves that may hand a card over, by the name of their tool.
var holderMoves = map[string]func(s *SQL, to string, by core.Actor) (core.Card, error){
	"status": func(s *SQL, to string, by core.Actor) (core.Card, error) {
		return s.SetStatus(context.Background(), ka(3), to, "moved", by)
	},
	"fail": func(s *SQL, _ string, by core.Actor) (core.Card, error) {
		return s.FailVerify(context.Background(), ka(3), "red", by)
	},
	"changes": func(s *SQL, _ string, by core.Actor) (core.Card, error) {
		return s.RequestChanges(context.Background(), ka(3), "rename it", by)
	},
	"pass": func(s *SQL, _ string, by core.Actor) (core.Card, error) {
		return s.PassCard(context.Background(), ka(3), "green", by)
	},
}

// TestHandOver: each move that changes the step hands the card over when the step is for another
// agent or model than the holder, and keeps the pick otherwise. claude holds the card throughout.
func TestHandOver(t *testing.T) {
	plan := func(agent, model *string) *core.Steps {
		return &core.Steps{Plan: &core.StepSetting{Agent: agent, Model: model}}
	}
	process := func(agent, model *string) *core.Steps {
		return &core.Steps{Process: &core.StepSetting{Agent: agent, Model: model}}
	}
	verify := func(agent, model *string) *core.Steps {
		return &core.Steps{Verify: &core.StepSetting{Agent: agent, Model: model}}
	}
	for _, tc := range []struct {
		name, from, move, to string
		model                string // the holder's, reported at its pick
		steps                *core.Steps
		card                 core.CardPatch // set with steps while the card is held
		branch               bool
		routine              bool
		passed               bool
		limit                bool   // the next failure or review round is the last
		want                 string // who the hand-over says the new step is for; "" = the pick is kept
	}{
		{name: "queued to planning, for another agent since", from: "queued", move: "status", to: "planning", steps: plan(new("codex"), nil)},

		{name: "plan done, another agent", from: "planning", move: "status", to: "processing", steps: process(new("codex"), new("gpt-5")), want: "process step is for codex agents on model gpt-5"},
		{name: "plan done, another model", from: "planning", move: "status", to: "processing", model: "claude-opus-5-5", steps: process(nil, new("sonnet")), want: "process step is for model sonnet"},
		{name: "plan done, model never reported", from: "planning", move: "status", to: "processing", steps: process(new("claude"), new("sonnet")), want: "process step is for claude agents on model sonnet"},
		{name: "plan done, holder matches", from: "planning", move: "status", to: "processing", model: "claude-sonnet-5", steps: process(new("claude"), new("sonnet"))},
		{name: "plan done, next step for any", from: "planning", move: "status", to: "processing", steps: plan(new("codex"), nil)},
		{name: "plan done, card given to another agent", from: "planning", move: "status", to: "processing", card: core.CardPatch{SetAgent: true, Agent: new("codex"), SetModel: true, Model: new("gpt-5")}},

		{name: "built, another agent", from: "processing", move: "status", to: "verifying", steps: verify(new("codex"), nil), branch: true, want: "verify step is for codex agents"},
		{name: "built, another agent, routine without a branch", from: "processing", move: "status", to: "verifying", steps: verify(new("codex"), nil), routine: true, want: "verify step is for codex agents"},
		{name: "built, holder matches, no branch", from: "processing", move: "status", to: "verifying", steps: verify(new("claude"), nil)},

		{name: "failed, another agent", from: "verifying", move: "fail", to: "processing", steps: process(new("codex"), nil), want: "process step is for codex agents"},
		{name: "failed, holder matches", from: "verifying", move: "fail", to: "processing", steps: process(new("claude"), nil)},
		{name: "failed at the limit", from: "verifying", move: "fail", to: "blocked", steps: verify(new("claude"), nil), card: core.CardPatch{SetAgent: true, Agent: new("codex")}, limit: true},

		{name: "back to processing, another agent", from: "verifying", move: "status", to: "processing", steps: process(new("codex"), nil), want: "process step is for codex agents"},
		{name: "back to processing, holder matches", from: "verifying", move: "status", to: "processing", steps: process(new("claude"), nil)},
		{name: "land fix, another agent", from: "verifying", move: "status", to: "processing", steps: process(new("codex"), nil), passed: true, want: "process step is for codex agents"},
		{name: "land fix, holder matches", from: "verifying", move: "status", to: "processing", steps: process(new("claude"), nil), passed: true},
		{name: "land fix, card given to another agent", from: "verifying", move: "status", to: "processing", card: core.CardPatch{SetAgent: true, Agent: new("codex")}, passed: true},

		{name: "changes requested, another agent", from: "verifying", move: "changes", to: "processing", steps: process(new("codex"), nil), passed: true, want: "process step is for codex agents"},
		{name: "changes requested, holder matches", from: "verifying", move: "changes", to: "processing", steps: process(new("claude"), nil), passed: true},
		{name: "changes requested at the limit", from: "verifying", move: "changes", to: "blocked", steps: verify(new("claude"), nil), card: core.CardPatch{SetAgent: true, Agent: new("codex")}, limit: true},

		{name: "passed", from: "verifying", move: "pass", to: "verifying", steps: verify(new("claude"), nil), card: core.CardPatch{SetAgent: true, Agent: new("codex")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			if tc.routine {
				markRoutine(t, s, ka(3))
			}
			claude := heldIn(t, s, ka(3), tc.from, tc.model, agentA)
			if tc.branch {
				link(t, s, ka(3), claude)
			}
			if tc.passed {
				markPassed(t, s, ka(3))
			}
			if tc.limit {
				if _, err := s.db.Exec(s.q("UPDATE cards SET verify_failures = 9, review_rounds = 9 WHERE key = ?"), ka(3)); err != nil {
					t.Fatal(err)
				}
			}
			tc.card.SetSteps, tc.card.Steps = true, tc.steps
			before, err := s.UpdateCard(context.Background(), ka(3), tc.card, human)
			if err != nil {
				t.Fatal(err)
			}

			c, err := holderMoves[tc.move](s, tc.to, claude)
			if err != nil {
				t.Fatal(err)
			}
			if c.Status != tc.to || !reflect.DeepEqual(c.LastQueue, before.LastQueue) {
				t.Fatalf("moved card = %+v, last queued %+v", c, before.LastQueue)
			}
			if c.HandedOver != (tc.want != "") || getCard(t, s, ka(3)).HandedOver {
				t.Fatalf("handedOver = %v, and stored %v", c.HandedOver, getCard(t, s, ka(3)).HandedOver)
			}
			e := last(c)
			if tc.want == "" {
				if slices.ContainsFunc(c.Activity, func(e core.Event) bool { return e.Kind == "release" }) {
					t.Fatalf("kept card logged a release: %+v", c.Activity)
				}
				if tc.to == "blocked" {
					if c.Pick != nil {
						t.Fatalf("blocked card is held: %+v", c.Pick)
					}
				} else if c.Pick == nil || c.Pick.Agent != agentA.Name || c.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
					t.Fatalf("pick = %+v, want claude's renewed at %s", c.Pick, e.At)
				}
				return
			}
			if c.Pick != nil || pickModel(t, s, ka(3)).Valid || pickTokenHash(t, s, ka(3)).Valid {
				t.Fatalf("handed over card is held: %+v", c.Pick)
			}
			if e.Kind != "release" || e.Actor != agentA || e.Text != "Handed over: the "+tc.want || e.From != "" || e.To != "" || c.UpdatedAt != e.At {
				t.Fatalf("hand-over event = %+v", e)
			}
			if moved := c.Activity[len(c.Activity)-2]; moved.From != tc.from || moved.To != tc.to || len(c.Activity) != len(before.Activity)+2 {
				t.Fatalf("move event = %+v", moved)
			}
		})
	}
}

// TestStepRefusals: a move with skills missing or without a branch to hand over changes nothing.
func TestStepRefusals(t *testing.T) {
	ctx := context.Background()
	own := &core.Steps{Plan: &core.StepSetting{Skills: &[]string{"wisdom:plan"}}}
	missing := func(step, skills string) string {
		return ka(3) + " cannot leave its " + step + " step: skills not reported: " + skills +
			"; run them and name them in skills (update the CardOut skill if yours does not report them)"
	}
	for _, tc := range []struct {
		name, from, to string // to "" passes the card
		steps          *core.Steps
		branch         bool
		by             core.Actor
		model          string
		skills         []string
		want           string
	}{
		{name: "plan", from: "planning", to: "processing", steps: own, by: agentA, model: "claude-opus-5-5", want: missing("plan", "wisdom:plan")},
		{name: "process", from: "processing", to: "verifying", by: agentA, model: "claude-sonnet-5", skills: []string{"Wisdom:code"}, want: missing("process", "wisdom:code, wisdom:commit")},
		{name: "verify", from: "verifying", by: agentB, skills: []string{"wisdom:test"}, want: missing("verify", "wisdom:review")},
		{name: "bad name", from: "planning", to: "processing", by: agentA, model: "opus", skills: []string{"no spaces"},
			want: "skills must list skill names of 1..100 [A-Za-z0-9_:/-], such as wisdom:code"},
		// the report is complete, so it was logged before the branch check refused
		{name: "no branch", from: "processing", to: "verifying", by: agentA, model: "claude-sonnet-5", skills: []string{"wisdom:code", "wisdom:commit"},
			want: ka(3) + " has no branch to hand over: push it and record it with card_link first"},
		{name: "skills before the branch", from: "processing", to: "verifying", by: agentA, model: "claude-sonnet-5", skills: []string{"wisdom:code"},
			want: missing("process", "wisdom:commit")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			syncRules(t, s, stepRules)
			setSteps(t, s, ka(3), tc.steps)
			by := heldIn(t, s, ka(3), tc.from, tc.model, tc.by)
			wantRefused(t, s, ka(3), core.Invalid, tc.want, func() error {
				if tc.to == "" {
					_, err := s.PassCard(ctx, ka(3), "green", by, tc.skills...)
					return err
				}
				_, err := s.SetStatus(ctx, ka(3), tc.to, "moved", by, tc.skills...)
				return err
			})
		})
	}
}

// TestStepsThroughThreeAgents takes one card from plan to pass, each step by its own agent, with a
// failed verification that goes back to the builder and returns. The skills reports are no comments,
// which the issue sync would post to GitHub.
func TestStepsThroughThreeAgents(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	syncRules(t, s, stepRules)
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	handed := func(c core.Card, err error) {
		t.Helper()
		if err != nil || !c.HandedOver || c.Pick != nil {
			t.Fatalf("handed over = %+v, %v", c, err)
		}
	}
	build := func(skills ...string) {
		t.Helper()
		_, by := holdModel(t, s, ka(3), "claude-sonnet-5", core.Actor{Kind: "agent", Name: "claude-builder"})
		link(t, s, ka(3), by)
		handed(s.SetStatus(ctx, ka(3), "verifying", "built", by, skills...))
		_, err := s.Comment(ctx, ka(3), "late", by)
		wantCode(t, err, core.Forbidden)
	}

	_, planner := holdModel(t, s, ka(3), "claude-opus-5-5", core.Actor{Kind: "agent", Name: "claude-planner"})
	if c, err := s.SetStatus(ctx, ka(3), "planning", "planning", planner, "wisdom:early"); err != nil || c.HandedOver || c.Pick == nil {
		t.Fatalf("queued to planning = %+v, %v", c, err)
	}
	handed(s.SetStatus(ctx, ka(3), "processing", "planned", planner, "wisdom:code")) // not enforced, logged all the same
	build("wisdom:commit", "wisdom:code", "wisdom:commit", "wisdom:extra")
	handed(s.FailVerify(ctx, ka(3), "red", hold(t, s, ka(3), agentB)))
	build("wisdom:code", "wisdom:commit")
	c, err := s.PassCard(ctx, ka(3), "green", hold(t, s, ka(3), agentB), "wisdom:review")
	if err != nil || c.HandedOver || c.Pick == nil || c.PassedAt == nil || c.VerifyFailures != 1 || c.Step != nil {
		t.Fatalf("passed = %+v, %v", c, err)
	}

	var got []string
	for _, e := range c.Activity {
		if e.Kind == "comment" || strings.HasPrefix(e.Text, "Skills run") || e.Kind == "release" || e.Kind == "pass" || e.To != "" {
			got = append(got, e.Actor.Name+" "+e.Kind+": "+e.Text)
		}
	}
	want := []string{
		"local queue: Queued",
		"claude-planner status: planning",
		"claude-planner link: Skills run in the plan step: wisdom:code",
		"claude-planner status: planned",
		"claude-planner release: Handed over: the process step is for model sonnet",
		"claude-builder link: Skills run in the process step: wisdom:commit, wisdom:code, wisdom:extra",
		"claude-builder status: built",
		"claude-builder release: Handed over: the verify step is for codex agents",
		"codex fail: red",
		"codex release: Handed over: the process step is for model sonnet",
		"claude-builder link: Skills run in the process step: wisdom:code, wisdom:commit",
		"claude-builder status: built",
		"claude-builder release: Handed over: the verify step is for codex agents",
		"codex link: Skills run in the verify step: wisdom:review",
		"codex pass: green",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("activity\n got %q\nwant %q", got, want)
	}

	b, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst := openStore(t)
	if _, err := dst.ImportBoard(ctx, b, core.OnConflictRefuse); err != nil {
		t.Fatalf("import of handed over cards: %v", err)
	}
	if in := getCard(t, dst, ka(3)); !reflect.DeepEqual(in.Activity, c.Activity) {
		t.Fatalf("imported activity = %+v", in.Activity)
	}
}

// TestPassReportsSkills: a goal, and a routine round that ends at its pass, log the skills once and
// before the pass.
func TestPassReportsSkills(t *testing.T) {
	ctx := context.Background()
	verify := &core.Steps{Verify: &core.StepSetting{Skills: &[]string{"wisdom:review"}}}
	for _, tc := range []struct {
		name, key, status string
		prep              func(s *SQL)
		kinds             []string
	}{
		{"goal", ka(2), "merged", func(s *SQL) { doneStory2(t, s) }, []string{"link", "pass"}},
		{"routine", ka(3), "initial", func(s *SQL) {
			markRoutine(t, s, ka(3))
			queue(t, s, ka(3))
			setStatus(t, s, ka(3), "verifying")
		}, []string{"link", "pass", "reinit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			tc.prep(s)
			giveAC(t, s, tc.key)
			setSteps(t, s, tc.key, verify)
			by := hold(t, s, tc.key, agentA)
			wantRefused(t, s, tc.key, core.Invalid, tc.key+" cannot leave its verify step: skills not reported: wisdom:review; run them and name them in skills "+
				"(update the CardOut skill if yours does not report them)", func() error {
				_, err := s.PassCard(ctx, tc.key, "green", by)
				return err
			})
			c, err := s.PassCard(ctx, tc.key, "green", by, "wisdom:review")
			if err != nil || c.Status != tc.status || c.Pick != nil || c.HandedOver {
				t.Fatalf("passed = %+v, %v", c, err)
			}
			got := kinds(c)
			if got = got[len(got)-len(tc.kinds):]; !slices.Equal(got, tc.kinds) {
				t.Fatalf("events = %v, want %v", got, tc.kinds)
			}
			if e := c.Activity[len(c.Activity)-len(tc.kinds)]; e.Text != "Skills run in the verify step: wisdom:review" || e.Actor != agentA {
				t.Fatalf("report = %+v", e)
			}
		})
	}
}
