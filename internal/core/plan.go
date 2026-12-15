// Plans: what a workspace may hold, how much it holds and its state against the plan.

package core

import "regexp"

// Built-in plans: every new workspace starts on PlanFree, and the default workspace is on
// PlanUnlimited. Neither can be changed through SetPlan.
const (
	PlanFree      = "free"
	PlanUnlimited = "unlimited"
)

// BuiltinPlan reports whether name is one of the built-in plans.
func BuiltinPlan(name string) bool { return name == PlanFree || name == PlanUnlimited }

// Plan is what a workspace may hold; a nil limit is no limit.
type Plan struct {
	Name       string `json:"name"`
	MaxRepos   *int   `json:"maxRepos"`
	MaxMembers *int   `json:"maxMembers"`
	MaxCards   *int   `json:"maxCards"`
}

// Usage is how much of its plan a workspace holds.
type Usage struct {
	Repos   int `json:"repos"`
	Members int `json:"members"`
	Cards   int `json:"cards"`
}

// WorkspacePlan is a workspace's plan with its usage, its state and, in grace, when that ends.
type WorkspacePlan struct {
	Workspace  string  `json:"workspace"`
	Plan       Plan    `json:"plan"`
	Usage      Usage   `json:"usage"`
	State      string  `json:"state"`
	GraceUntil *string `json:"graceUntil"`
}

// States of a workspace against its plan. A workspace holding more than its plan allows (put
// on a smaller plan, say) moves from StateOK to StateGrace, where everything still works, for
// the grace period; still over at its end, it turns StateReadOnly. Back within
// its plan, from either, it is StateOK again at once. While it is read only, the writes scoped
// to it answer ReadOnly.
const (
	StateOK       = "ok"
	StateGrace    = "grace"
	StateReadOnly = "read_only"
)

// DefaultGraceDays is the grace period when the server sets none.
const DefaultGraceDays = 14

// planPattern: 2–40 characters of [a-z0-9-], starting with a letter.
var planPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)

// ValidPlanName reports whether name may name a plan.
func ValidPlanName(name string) bool { return planPattern.MatchString(name) }

// CheckPlanLimit rejects a plan limit below least; nil is no limit.
func CheckPlanLimit(v *int, what string, least int) error {
	if v != nil && *v < least {
		return Errorf(Invalid, "%s must be %d or more, or null for no limit", what, least)
	}
	return nil
}

// OverPlan reports whether usage passes any of plan's limits.
func OverPlan(p Plan, u Usage) bool {
	past := func(max *int, have int) bool { return max != nil && have > *max }
	return past(p.MaxRepos, u.Repos) || past(p.MaxMembers, u.Members) || past(p.MaxCards, u.Cards)
}
