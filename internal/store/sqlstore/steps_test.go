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
	verify := &core.Steps{Verify: &core.StepSetting{Skills: &[]string{"wisdom:review"}}}
	setSteps(t, s, ka(3), verify)
	if c = passed(t, s, ka(3)); c.Round != 1 || c.Status != "initial" {
		t.Fatalf("round = %+v", c)
	}
	wantSteps(t, c, verify)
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
