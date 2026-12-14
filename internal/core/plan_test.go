// Tests of the plan limits.

package core

import "testing"

func TestCheckPlanLimit(t *testing.T) {
	if err := CheckPlanLimit(nil, "maxRepos", 0); err != nil {
		t.Error(err)
	}
	if err := CheckPlanLimit(new(1), "maxMembers", 1); err != nil {
		t.Error(err)
	}
	err := CheckPlanLimit(new(0), "maxMembers", 1)
	if CodeOf(err) != Invalid || err.Error() != "maxMembers must be 1 or more, or null for no limit" {
		t.Errorf("below the least: %v", err)
	}
}

func TestOverPlan(t *testing.T) {
	plan := Plan{Name: "small", MaxRepos: new(2), MaxMembers: new(3), MaxCards: new(10)}
	for _, tc := range []struct {
		plan  Plan
		usage Usage
		want  bool
	}{
		{plan, Usage{Repos: 2, Members: 3, Cards: 10}, false},
		{plan, Usage{Repos: 3}, true},
		{plan, Usage{Members: 4}, true},
		{plan, Usage{Cards: 11}, true},
		{Plan{Name: PlanUnlimited}, Usage{Repos: 1000, Members: 1000, Cards: 1000}, false},
	} {
		if OverPlan(tc.plan, tc.usage) != tc.want {
			t.Errorf("OverPlan(%s, %+v) != %v", tc.plan.Name, tc.usage, tc.want)
		}
	}
}
