// Tests of the card hierarchy.

package core

import (
	"strings"
	"testing"
)

func TestPlacement(t *testing.T) {
	tests := []struct {
		typ, parent string // parent "" is the top level
		ok          bool
	}{
		{"epic", "", true},
		{"epic", "epic", false},
		{"epic", "story", false},
		{"epic", "task", false},
		{"story", "", true},
		{"story", "epic", true},
		{"story", "story", false},
		{"story", "bug", false},
		{"task", "", true},
		{"task", "story", true},
		{"task", "epic", false},
		{"task", "task", false},
		{"bug", "", true},
		{"bug", "story", true},
		{"bug", "epic", false},
		{"bug", "bug", false},
	}
	for _, tt := range tests {
		var parent *string
		if tt.parent != "" {
			parent = &tt.parent
		}
		err := CheckPlacement(tt.typ, parent)
		if tt.ok && err != nil {
			t.Errorf("%s beneath %q: %v", tt.typ, tt.parent, err)
		}
		if !tt.ok {
			wantCode(t, err, Invalid)
			if why := Placement(tt.typ, parent); !strings.Contains(why, tt.parent) {
				t.Errorf("%s beneath %s: reason %q does not name the parent type", tt.typ, tt.parent, why)
			}
		}
	}
}

func TestLevels(t *testing.T) {
	for typ, want := range map[string]int{"epic": 0, "story": 1, "task": 2, "bug": 2} {
		if got := Level(typ); got != want {
			t.Errorf("Level(%s) = %d, want %d", typ, got, want)
		}
	}
	for _, tc := range []struct {
		l         int
		typ, want string
	}{
		{0, "task", "epic"}, {1, "bug", "story"}, {2, "bug", "bug"}, {2, "story", "task"}, {2, "", "task"},
	} {
		if got := atLevel(tc.l, tc.typ); got != tc.want {
			t.Errorf("atLevel(%d, %q) = %s, want %s", tc.l, tc.typ, got, tc.want)
		}
	}
	for typ, want := range map[string]bool{"epic": true, "story": true, "task": false, "bug": false} {
		if got := IsGoal(Card{Type: typ}); got != want {
			t.Errorf("IsGoal(%s) = %v", typ, got)
		}
	}
	if Article("epic") != "an epic" || Article("bug") != "a bug" {
		t.Error("Article")
	}
}

func TestCheckParentOpen(t *testing.T) {
	for _, tc := range []struct {
		parent Card
		code   Code
	}{
		{Card{Key: "p", Status: "queued"}, ""},
		{Card{Key: "p", Status: "closed", Derived: true}, ""},
		{Card{Key: "p", Status: "closed"}, Forbidden},
	} {
		if err := CheckParentOpen(tc.parent); CodeOf(err) != tc.code {
			t.Errorf("%+v: err = %v, want code %q", tc.parent, err, tc.code)
		}
	}
	if err := CheckPlacement("task", nil); err != nil {
		t.Error(err)
	}
}
