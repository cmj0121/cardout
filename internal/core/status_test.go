// Tests of the derived statuses.

package core

import "testing"

func TestDeriveStatus(t *testing.T) {
	for _, tc := range []struct {
		children     []string
		want, legacy string
	}{
		{nil, "initial", "initial"},
		{[]string{"initial", "initial"}, "initial", "initial"},
		{[]string{"initial", "queued"}, "queued", "queued"},
		{[]string{"merged", "initial"}, "queued", "queued"},
		{[]string{"blocked"}, "queued", "queued"},
		{[]string{"closed", "closed"}, "closed", "closed"},
		{[]string{"merged", "closed"}, "verifying", "merged"},
		{[]string{"merged"}, "verifying", "merged"},
	} {
		if got := DeriveStatus(tc.children); got != tc.want {
			t.Errorf("DeriveStatus(%v) = %s, want %s", tc.children, got, tc.want)
		}
		if got := LegacyDeriveStatus(tc.children); got != tc.legacy {
			t.Errorf("LegacyDeriveStatus(%v) = %s, want %s", tc.children, got, tc.legacy)
		}
	}
}

func TestGoalStatus(t *testing.T) {
	for _, tc := range []struct{ derived, stored, want string }{
		{"verifying", "merged", "merged"},
		{"verifying", "blocked", "blocked"},
		{"verifying", "initial", "verifying"},
		{"queued", "merged", "queued"},
		{"closed", "blocked", "closed"},
	} {
		if got := GoalStatus(tc.derived, tc.stored); got != tc.want {
			t.Errorf("GoalStatus(%s, %s) = %s, want %s", tc.derived, tc.stored, got, tc.want)
		}
	}
}
