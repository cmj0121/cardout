// Tests of the block causes.

package core

import (
	"slices"
	"testing"
)

func TestAgentBlockCause(t *testing.T) {
	if c, err := AgentBlockCause(""); c != BlockUnknown || err != nil {
		t.Errorf(`"" = %q, %v`, c, err)
	}
	for _, cause := range AgentBlockCauses {
		if c, err := AgentBlockCause(cause); c != cause || err != nil {
			t.Errorf("%s = %q, %v", cause, c, err)
		}
	}
	for _, cause := range BlockCauses {
		if slices.Contains(AgentBlockCauses, cause) {
			continue
		}
		if _, err := AgentBlockCause(cause); CodeOf(err) != Invalid {
			t.Errorf("the server's own cause %s: err = %v, want Invalid", cause, err)
		}
	}
	_, err := AgentBlockCause("bored")
	if want := "cause must be one of question, proposal, gaps, agent_failed, rules_change"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestCheckBlockCause(t *testing.T) {
	for _, tc := range []struct {
		status string
		cause  *string
		want   string
		code   Code
	}{
		{status: "queued", cause: new(BlockGaps)},
		{status: "blocked", want: BlockUnknown},
		{status: "blocked", cause: new(BlockMergeLimit), want: BlockMergeLimit},
		{status: "blocked", cause: new("bored"), code: Invalid},
	} {
		got, err := CheckBlockCause("CO-AAAAAAAA-1", tc.status, tc.cause)
		if CodeOf(err) != tc.code || Deref(got) != tc.want || (got == nil) != (tc.want == "") {
			t.Errorf("%s %q: got %q, %v", tc.status, Deref(tc.cause), Deref(got), err)
		}
	}
}
