// Tests of a card's steps: their form, which setting wins and the skills reported on leaving one.

package core

import (
	"cmp"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestCheckSteps(t *testing.T) {
	for name, steps := range map[string]*Steps{
		"nil": nil, "no step": {}, "empty step": {Plan: &StepSetting{}},
		"blank step": {Verify: &StepSetting{Agent: new(" "), Model: new("")}},
	} {
		if got, err := CheckSteps(steps, "steps"); got != nil || err != nil {
			t.Errorf("%s: CheckSteps = %+v, %v; want nil", name, got, err)
		}
	}
	got, err := CheckSteps(&Steps{
		Plan:    &StepSetting{Agent: new(" Claude "), Model: new(" opus "), Skills: &[]string{"b", "a"}},
		Process: &StepSetting{},
		Verify:  &StepSetting{Skills: &[]string{}},
	}, "steps")
	want := &Steps{
		Plan:   &StepSetting{Agent: new("claude"), Model: new("opus"), Skills: &[]string{"b", "a"}},
		Verify: &StepSetting{Skills: &[]string{}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("CheckSteps = %s, %v; want %s", got.Text(), err, want.Text())
	}
	_, err = CheckSteps(&Steps{Process: &StepSetting{Model: new("gpt 5")}}, "steps")
	wantCode(t, err, Invalid)
	if want := "steps.process.model must start with a letter or digit and hold only letters, digits and . _ : / @ [ ] -"; err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}

func TestStepsText(t *testing.T) {
	for want, steps := range map[string]*Steps{
		"none": nil,
		"plan (opus; wisdom:architecture), verify (codex)": {
			Plan:   &StepSetting{Model: new("opus"), Skills: &[]string{"wisdom:architecture"}},
			Verify: &StepSetting{Agent: new("codex")},
		},
		"plan (no skills), process (codex gpt-5; a, b)": {
			Plan:    &StepSetting{Skills: &[]string{}},
			Process: &StepSetting{Agent: new("codex"), Model: new("gpt-5"), Skills: &[]string{"a", "b"}},
		},
	} {
		if got := steps.Text(); got != want {
			t.Errorf("Text = %q, want %q", got, want)
		}
	}
}

func TestStepOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		card Card
		want string
	}{
		{"initial", Card{Type: "task", Status: "initial"}, ""},
		{"queued", Card{Type: "task", Status: "queued"}, StepPlan},
		{"planning", Card{Type: "bug", Status: "planning"}, StepPlan},
		{"processing", Card{Type: "task", Status: "processing"}, StepProcess},
		{"verifying", Card{Type: "task", Status: "verifying"}, StepVerify},
		{"passed", Card{Type: "task", Status: "verifying", PassedAt: new("2026-01-01T00:00:00Z")}, ""},
		{"blocked", Card{Type: "task", Status: "blocked"}, ""},
		{"merged", Card{Type: "task", Status: "merged"}, ""},
		{"closed", Card{Type: "task", Status: "closed"}, ""},
		{"empty goal queued", Card{Type: "epic", Status: "queued"}, StepPlan},
		{"empty goal planning", Card{Type: "story", Status: "planning"}, StepPlan},
		{"goal with a derived queued", Card{Type: "story", Status: "queued", Derived: true}, ""},
		{"goal verifying", Card{Type: "epic", Status: "verifying", Derived: true}, StepVerify},
	} {
		if got := StepOf(tc.card); got != tc.want {
			t.Errorf("%s: StepOf = %q, want %q", tc.name, got, tc.want)
		}
		if got := ResolveStep(tc.card, DefaultRules()); (got == nil) != (tc.want == "") {
			t.Errorf("%s: ResolveStep = %+v", tc.name, got)
		}
	}
}

func TestResolveStep(t *testing.T) {
	plan := func(agent, model string, skills ...string) *Steps {
		set := &StepSetting{Agent: NonEmpty(agent), Model: NonEmpty(model)}
		if skills != nil {
			set.Skills = &skills
		}
		return &Steps{Plan: set}
	}
	none := []string{}
	for _, tc := range []struct {
		name         string
		typ          string // "" = task
		agent, model string // the card's own
		steps, repo  *Steps
		want         Step
	}{
		{name: "nothing set", want: Step{Skills: []string{"all"}}},
		{name: "another step set", steps: &Steps{Verify: plan("codex", "", "x").Plan}, repo: &Steps{Process: plan("codex", "", "y").Plan},
			want: Step{Skills: []string{"all"}}},

		// The pair: card step, card, repository step; the first that names either half gives both.
		{name: "card step over all", agent: "claude", model: "sonnet", steps: plan("", "opus"), repo: plan("codex", "gpt-5"),
			want: Step{Model: new("opus"), Source: PairFromStep, Skills: []string{"all"}}},
		{name: "card over repository", agent: "claude", repo: plan("codex", "gpt-5"),
			want: Step{Agent: new("claude"), Source: PairFromCard, Skills: []string{"all"}}},
		{name: "repository", repo: plan("codex", "gpt-5"),
			want: Step{Agent: new("codex"), Model: new("gpt-5"), Source: PairFromRules, Skills: []string{"all"}}},
		{name: "card step with skills alone leaves the pair", agent: "claude", steps: plan("", "", "own"), repo: plan("codex", ""),
			want: Step{Agent: new("claude"), Source: PairFromCard, Skills: []string{"own"}, Enforced: true}},
		{name: "repository pair under a card step with skills alone", steps: plan("", "", "own"), repo: plan("codex", "", "repo"),
			want: Step{Agent: new("codex"), Source: PairFromRules, Skills: []string{"own"}, Enforced: true}},

		// The skills: card step, repository step for its own agent, agents.skills.
		{name: "card step's empty list", steps: plan("", "", none...), repo: plan("", "", "repo"), want: Step{Skills: none}},
		{name: "repository skills", repo: plan("codex", "", "repo"),
			want: Step{Agent: new("codex"), Source: PairFromRules, Skills: []string{"repo"}, Enforced: true}},
		{name: "repository skills without a pair", repo: plan("", "", "repo"), want: Step{Skills: []string{"repo"}, Enforced: true}},
		{name: "repository's empty list", repo: plan("", "", none...), want: Step{Skills: none}},
		{name: "repository skills under a card's agent", agent: "claude", repo: plan("codex", "", "repo"),
			want: Step{Agent: new("claude"), Source: PairFromCard, Skills: []string{"all"}}},
		{name: "repository skills for any agent under a card's agent", agent: "claude", repo: plan("", "opus", "repo"),
			want: Step{Agent: new("claude"), Source: PairFromCard, Skills: []string{"all"}}},
		{name: "repository skills under the same agent", agent: "codex", model: "gpt-6", repo: plan("codex", "gpt-5", "repo"),
			want: Step{Agent: new("codex"), Model: new("gpt-6"), Source: PairFromCard, Skills: []string{"repo"}, Enforced: true}},
		{name: "repository skills under a card's model that replaces its agent", model: "opus", repo: plan("codex", "", "repo"),
			want: Step{Model: new("opus"), Source: PairFromCard, Skills: []string{"all"}}},
		{name: "repository skills under a card's model", model: "opus", repo: plan("", "sonnet", "repo"),
			want: Step{Model: new("opus"), Source: PairFromCard, Skills: []string{"repo"}, Enforced: true}},
		{name: "repository skills under a card step's agent", steps: plan("claude", ""), repo: plan("codex", "", "repo"),
			want: Step{Agent: new("claude"), Source: PairFromStep, Skills: []string{"all"}}},
		{name: "repository skills under a card step's same agent", steps: plan("codex", ""), repo: plan("codex", "", "repo"),
			want: Step{Agent: new("codex"), Source: PairFromStep, Skills: []string{"repo"}, Enforced: true}},

		// A goal takes the repository step's pair, not its skills.
		{name: "goal", typ: "epic", repo: plan("codex", "", "repo"),
			want: Step{Agent: new("codex"), Source: PairFromRules, Skills: []string{"all"}}},
		{name: "goal's own step", typ: "story", steps: plan("", "", "own"), repo: plan("codex", "", "repo"),
			want: Step{Agent: new("codex"), Source: PairFromRules, Skills: []string{"own"}, Enforced: true}},
		{name: "bug", typ: "bug", repo: plan("", "", "repo"), want: Step{Skills: []string{"repo"}, Enforced: true}},
	} {
		c := Card{Type: "task", Status: "queued", Agent: NonEmpty(tc.agent), Model: NonEmpty(tc.model), Steps: tc.steps}
		if tc.typ != "" {
			c.Type = tc.typ
		}
		r := DefaultRules()
		r.Skills, r.Steps = []string{"all"}, tc.repo
		tc.want.Name = StepPlan
		if got := ResolveStep(c, r); !reflect.DeepEqual(*got, tc.want) {
			t.Errorf("%s: step = %+v (%q, %q), want %+v", tc.name, *got, Deref(got.Agent), Deref(got.Model), tc.want)
		}
	}
}

// A write through a resolved step must not reach the rules or the card it came from.
func TestResolveStepCopies(t *testing.T) {
	set := func() *Steps {
		return &Steps{Plan: &StepSetting{Agent: new("codex"), Model: new("gpt-5"), Skills: &[]string{"a"}}}
	}
	for name, tc := range map[string]struct{ card, rules *Steps }{"rules": {nil, set()}, "card step": {set(), nil}} {
		step := ResolveStep(Card{Type: "task", Status: "queued", Steps: tc.card}, Rules{Steps: tc.rules})
		*step.Agent, *step.Model, step.Skills[0] = "x", "x", "x"
		if got := cmp.Or(tc.card, tc.rules); !reflect.DeepEqual(got, set()) {
			t.Errorf("%s: steps = %s, want %s", name, got.Text(), set().Text())
		}
	}
	c := Card{Type: "task", Status: "queued", Agent: new("codex"), Model: new("gpt-5")}
	step := ResolveStep(c, Rules{})
	*step.Agent, *step.Model = "x", "x"
	if *c.Agent != "codex" || *c.Model != "gpt-5" {
		t.Errorf("card: agent = %q, model = %q", *c.Agent, *c.Model)
	}
}

func TestResolveStepJSON(t *testing.T) {
	got, err := json.Marshal(ResolveStep(Card{Type: "task", Status: "queued"}, Rules{}))
	want := `{"name":"plan","agent":null,"model":null,"source":"","skills":[],"enforced":false}`
	if err != nil || string(got) != want {
		t.Errorf("step = %s, %v; want %s", got, err, want)
	}
}

func TestPickPair(t *testing.T) {
	c := Card{Agent: new("claude"), Model: new("opus")}
	if a, m := c.PickPair(); Deref(a) != "claude" || Deref(m) != "opus" {
		t.Errorf("in no step: %q, %q", Deref(a), Deref(m))
	}
	c.Step = &Step{Name: StepPlan, Agent: new("codex")}
	if a, m := c.PickPair(); Deref(a) != "codex" || m != nil {
		t.Errorf("in a step: %q, %q", Deref(a), Deref(m))
	}
}

func TestCheckReport(t *testing.T) {
	enforced := &Step{Name: StepProcess, Skills: []string{"a", "b", "c"}, Enforced: true}
	names := func(n int) []string { return strings.Split(strings.Trim(skillList(n), "[]"), ", ") }
	for _, tc := range []struct {
		name           string
		step           *Step
		reported, want []string
		err            string
	}{
		{name: "no step", reported: []string{"b", "a", "b"}, want: []string{"b", "a"}},
		{name: "nothing to report", step: &Step{Name: StepPlan, Skills: []string{"a"}}},
		{name: "all and more", step: enforced, reported: []string{"c", "x", "b", "a", "c"}, want: []string{"c", "x", "b", "a"}},
		{name: "most names", reported: names(50), want: names(50)},
		{name: "missing", step: enforced, reported: []string{"b", "A"},
			err: "3F9A1B2C-1 cannot leave its process step: skills not reported: a, c; run them and name them in skills " +
				"(update the CardOut skill if yours does not report them)"},
		{name: "bad name", reported: []string{"a b"},
			err: "skills must list skill names of 1..100 [A-Za-z0-9_:/-], such as wisdom:code"},
		{name: "too many", reported: names(51), err: "skills has 51 items, the limit is 50"},
	} {
		got, err := CheckReport("3F9A1B2C-1", tc.step, tc.reported)
		if tc.err != "" {
			if CodeOf(err) != Invalid || err.Error() != tc.err || got != nil {
				t.Errorf("%s: = %v, %v; want %q", tc.name, got, err, tc.err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}
