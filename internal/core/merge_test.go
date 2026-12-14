// Tests of which cards may merge.

package core

import "testing"

func TestMergeable(t *testing.T) {
	passed := new("2026-01-02T03:04:05.000Z")
	for _, tc := range []struct {
		name          string
		card          Card
		strict, loose bool
	}{
		{"passed and verifying", Card{Status: "verifying", PassedAt: passed}, true, true},
		{"verifying, not passed", Card{Status: "verifying"}, false, true},
		{"processing", Card{Status: "processing", PassedAt: passed}, false, true},
		{"initial", Card{Status: "initial"}, false, true},
		{"merged", Card{Status: "merged"}, false, false},
		{"closed", Card{Status: "closed"}, false, false},
		{"blocked on a rules change", Card{Status: "blocked", BlockCause: new(BlockRulesChange)}, true, true},
		{"blocked on a question", Card{Status: "blocked", BlockCause: new(BlockQuestion)}, false, false},
		{"blocked without a cause", Card{Status: "blocked"}, false, false},
		{"a routine task between rounds", Card{Status: "queued", Routine: true}, false, false},
		{"a routine task not yet queued", Card{Status: "initial", Routine: true}, false, false},
		{"a routine task in its round", Card{Status: "verifying", Routine: true, PassedAt: passed}, true, true},
	} {
		if got := Mergeable(tc.card, true); got != tc.strict {
			t.Errorf("%s, strict: %v", tc.name, got)
		}
		if got := Mergeable(tc.card, false); got != tc.loose {
			t.Errorf("%s, not strict: %v", tc.name, got)
		}
	}
}
