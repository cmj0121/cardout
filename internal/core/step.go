// The steps of a card (plan, process, verify): who works each, the skills it must run and which
// setting wins.

package core

import (
	"slices"
	"strings"
)

// Step names.
const (
	StepPlan    = "plan"
	StepProcess = "process"
	StepVerify  = "verify"
)

// Where a step's agent and model come from; "" when nothing names either.
const (
	PairFromStep  = "step"  // the card's own setting for the step
	PairFromCard  = "card"  // the card's own agent and model
	PairFromRules = "rules" // the repository's setting for the step
)

// MaxReportedSkills is the most skills a report on leaving a step may name.
const MaxReportedSkills = 50

// StepSetting is who works one step and the skills it must run; a nil field is not set.
type StepSetting struct {
	Agent  *string   `json:"agent,omitempty"`
	Model  *string   `json:"model,omitempty"`
	Skills *[]string `json:"skills,omitempty"` // non-nil and empty = no skills
}

// Steps are the settings of a repository's or a card's steps; a nil step is not set.
type Steps struct {
	Plan    *StepSetting `json:"plan,omitempty"`
	Process *StepSetting `json:"process,omitempty"`
	Verify  *StepSetting `json:"verify,omitempty"`
}

// Step is the step a card is in, resolved: who may pick it now and the skills to run before it leaves.
type Step struct {
	Name     string   `json:"name"`
	Agent    *string  `json:"agent"`    // null = any
	Model    *string  `json:"model"`    // null = any
	Source   string   `json:"source"`   // PairFrom*, or ""
	Skills   []string `json:"skills"`   // never nil
	Enforced bool     `json:"enforced"` // leaving the step needs Skills reported
}

// CheckSteps normalises steps with CheckCardAgent, CheckCardModel and the skills check; a step that
// sets nothing becomes nil, and steps with no step nil. where prefixes errors: "agents.steps" for
// rules, "steps" for a card.
func CheckSteps(steps *Steps, where string) (*Steps, error) {
	if steps == nil {
		return nil, nil
	}
	var out Steps
	for _, step := range []struct {
		name string
		in   *StepSetting
		out  **StepSetting
	}{
		{StepPlan, steps.Plan, &out.Plan},
		{StepProcess, steps.Process, &out.Process},
		{StepVerify, steps.Verify, &out.Verify},
	} {
		set, err := checkStep(step.in)
		if err != nil {
			return nil, Errorf(Invalid, "%s.%s.%s", where, step.name, err.Error())
		}
		*step.out = set
	}
	if out == (Steps{}) {
		return nil, nil
	}
	return &out, nil
}

// checkStep is CheckSteps for one step.
func checkStep(in *StepSetting) (*StepSetting, error) {
	if in == nil {
		return nil, nil
	}
	var out StepSetting
	var err error
	if out.Agent, out.Model, err = CheckAssign(in.Agent, in.Model); err != nil {
		return nil, err
	}
	if in.Skills != nil {
		skills, err := parseSkills(*in.Skills, "skills")
		if err != nil {
			return nil, err
		}
		out.Skills = &skills
	}
	if out == (StepSetting{}) {
		return nil, nil
	}
	return &out, nil
}

// Text is a card's steps for its activity: "plan (opus; wisdom:architecture), verify (codex)",
// "none" when nil.
func (s *Steps) Text() string {
	var steps []string
	for _, name := range []string{StepPlan, StepProcess, StepVerify} {
		set := s.of(name)
		if set == nil {
			continue
		}
		var parts []string
		if pair := strings.TrimSpace(Deref(set.Agent) + " " + Deref(set.Model)); pair != "" {
			parts = append(parts, pair)
		}
		if set.Skills != nil {
			skills := strings.Join(*set.Skills, ", ")
			if skills == "" {
				skills = "no skills"
			}
			parts = append(parts, skills)
		}
		steps = append(steps, name+" ("+strings.Join(parts, "; ")+")")
	}
	if steps == nil {
		return "none"
	}
	return strings.Join(steps, ", ")
}

// of is the setting of the step called name, nil when it is not set.
func (s *Steps) of(name string) *StepSetting {
	if s == nil {
		return nil
	}
	switch name {
	case StepPlan:
		return s.Plan
	case StepProcess:
		return s.Process
	case StepVerify:
		return s.Verify
	}
	return nil
}

// StepOf is the name of the step c is in, "" when none: a passed card is in none, nor is a goal
// queued only because its children are.
func StepOf(c Card) string {
	if c.PassedAt != nil {
		return ""
	}
	switch c.Status {
	case "queued", "planning":
		if c.Derived {
			return ""
		}
		return StepPlan
	case "processing":
		return StepProcess
	case "verifying":
		return StepVerify
	}
	return ""
}

// ResolveStep is c's step under r, nil when it is in none.
func ResolveStep(c Card, r Rules) *Step {
	name := StepOf(c)
	if name == "" {
		return nil
	}
	own, repo := Deref(c.Steps.of(name)), Deref(r.Steps.of(name))
	step := &Step{Name: name}
	// The first setting that names an agent or a model gives both.
	switch {
	case own.Agent != nil || own.Model != nil:
		step.Agent, step.Model, step.Source = own.Agent, own.Model, PairFromStep
	case c.Agent != nil || c.Model != nil:
		step.Agent, step.Model, step.Source = c.Agent, c.Model, PairFromCard
	case repo.Agent != nil || repo.Model != nil:
		step.Agent, step.Model, step.Source = repo.Agent, repo.Model, PairFromRules
	}
	// The rules and the card are shared: the step holds copies.
	if step.Agent != nil {
		step.Agent = new(*step.Agent)
	}
	if step.Model != nil {
		step.Model = new(*step.Model)
	}
	fromCard := step.Source == PairFromStep || step.Source == PairFromCard
	skills := r.Skills
	switch {
	case own.Skills != nil:
		skills, step.Enforced = *own.Skills, len(*own.Skills) > 0
	// The repository chose these skills for code, and for its own agent's machine.
	case repo.Skills != nil && !IsGoal(c) && (!fromCard || EqualPtr(step.Agent, repo.Agent)):
		skills, step.Enforced = *repo.Skills, len(*repo.Skills) > 0
	}
	step.Skills = append([]string{}, skills...)
	return step
}

// PickPair is the agent and model c is for now: its Step's, or its own when it is in no step.
func (c Card) PickPair() (agent, model *string) {
	if c.Step != nil {
		return c.Step.Agent, c.Step.Model
	}
	return c.Agent, c.Model
}

// CheckReport checks the skills reported on leaving s (nil = no step) and returns them without
// repeats, in order.
func CheckReport(key string, s *Step, reported []string) ([]string, error) {
	if len(reported) > MaxReportedSkills {
		return nil, Errorf(Invalid, "skills has %d items, the limit is %d", len(reported), MaxReportedSkills)
	}
	var skills []string
	for _, name := range reported {
		if err := checkSkill(name, "skills"); err != nil {
			return nil, err
		}
		if !slices.Contains(skills, name) {
			skills = append(skills, name)
		}
	}
	if s == nil || !s.Enforced {
		return skills, nil
	}
	var missing []string
	for _, name := range s.Skills {
		if !slices.Contains(skills, name) {
			missing = append(missing, name)
		}
	}
	if missing != nil {
		return nil, Errorf(Invalid, "%s cannot leave its %s step: skills not reported: %s; run them and name them in skills "+
			"(update the CardOut skill if yours does not report them)", key, s.Name, strings.Join(missing, ", "))
	}
	return skills, nil
}
