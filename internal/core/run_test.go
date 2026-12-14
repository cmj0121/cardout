// Tests of the run report checks.

package core

import (
	"strings"
	"testing"
)

func TestCheckRunReport(t *testing.T) {
	const repo = "0A1B2C3D"
	in := NewRunReport{Repo: repo, Run: "  ", Reason: " queue empty ", Text: " # Done\n", Cards: []RunCard{
		{Key: " CO-0A1B2C3D-1 ", Outcome: " landed ", Reason: " merged "}, {Key: "CO-0A1B2C3D-2", Outcome: "skipped"}}}
	got, err := CheckRunReport(in, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if got.Repo != repo || got.Run != "claude" || got.Reason != "queue empty" || got.Text != "# Done" || len(got.Cards) != 2 ||
		got.Cards[0] != (RunCard{Key: "CO-0A1B2C3D-1", Outcome: "landed", Reason: "merged"}) || got.Cards[1].Reason != "" {
		t.Errorf("checked = %+v", got)
	}
	if got, err := CheckRunReport(NewRunReport{Repo: repo, Run: " nightly ", Reason: "done"}, "claude"); err != nil || got.Run != "nightly" || got.Cards == nil {
		t.Errorf("a named run without cards = %+v, %v", got, err)
	}

	card := func(c RunCard) NewRunReport { return NewRunReport{Repo: repo, Reason: "done", Cards: []RunCard{c}} }
	for _, tc := range []struct {
		name string
		in   NewRunReport
		say  string
	}{
		{"no run name", NewRunReport{Repo: repo, Reason: "done"}, "run is required"},
		{"long run name", NewRunReport{Repo: repo, Run: strings.Repeat("r", MaxRunName+1), Reason: "done"}, "run is 101 characters"},
		{"no reason", NewRunReport{Repo: repo, Run: "r"}, "reason is required"},
		{"long text", NewRunReport{Repo: repo, Run: "r", Reason: "done", Text: strings.Repeat("t", MaxRunText+1)}, "text is 20001 characters"},
		{"too many cards", NewRunReport{Repo: repo, Run: "r", Reason: "done", Cards: make([]RunCard, MaxRunCards+1)}, "a run report holds at most 200 cards"},
		{"a short key", card(RunCard{Key: "CO-1", Outcome: "landed"}), `card key "CO-1" is not a card of repository 0A1B2C3D`},
		{"another repository's card", card(RunCard{Key: "CO-FFFFFFFF-1", Outcome: "landed"}), "is not a card of repository"},
		{"no outcome", card(RunCard{Key: "CO-0A1B2C3D-1"}), "outcome of CO-0A1B2C3D-1 is required"},
		{"long outcome", card(RunCard{Key: "CO-0A1B2C3D-1", Outcome: strings.Repeat("o", MaxRunOutcome+1)}), "outcome of CO-0A1B2C3D-1 is 41 characters"},
		{"long card reason", card(RunCard{Key: "CO-0A1B2C3D-1", Outcome: "landed", Reason: strings.Repeat("r", MaxRunReason+1)}), "reason of CO-0A1B2C3D-1 is 1001 characters"},
	} {
		agent := "claude"
		if strings.HasPrefix(tc.name, "no run name") {
			agent = " "
		}
		if tc.in.Run == "" && agent != " " {
			tc.in.Run = "r"
		}
		if _, err := CheckRunReport(tc.in, agent); CodeOf(err) != Invalid || !strings.Contains(err.Error(), tc.say) {
			t.Errorf("%s: err = %v, want Invalid with %q", tc.name, err, tc.say)
		}
	}
}
