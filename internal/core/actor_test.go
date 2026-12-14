// Tests of the actor checks.

package core

import (
	"strings"
	"testing"
)

func TestAgentActor(t *testing.T) {
	got, err := AgentActor(Actor{Kind: "agent", Name: "  claude  ", Member: "alice", Token: "secret"})
	if err != nil || got != (Actor{Kind: "agent", Name: "claude"}) {
		t.Fatalf("AgentActor = %+v, %v", got, err)
	}
	for _, by := range []Actor{
		{Kind: "human", Name: "alice"},
		{Kind: "system", Name: "merge-check"},
		{Kind: "agent", Name: "  "},
		{Kind: "agent", Name: strings.Repeat("a", MaxAgentName+1)},
	} {
		if _, err := AgentActor(by); CodeOf(err) != Invalid {
			t.Errorf("AgentActor(%+v) err = %v, want Invalid", by, err)
		}
	}
}

func TestWorkerActor(t *testing.T) {
	for _, kind := range []string{"agent", "system"} {
		got, err := WorkerActor(Actor{Kind: kind, Name: " worker "})
		if err != nil || got != (Actor{Kind: kind, Name: "worker"}) {
			t.Errorf("WorkerActor(%s) = %+v, %v", kind, got, err)
		}
	}
	for _, by := range []Actor{{Kind: "human", Name: "alice"}, {Kind: "system", Name: ""}} {
		if _, err := WorkerActor(by); CodeOf(err) != Invalid {
			t.Errorf("WorkerActor(%+v) err = %v, want Invalid", by, err)
		}
	}
	if _, err := WorkerActor(Actor{Kind: "system"}); err == nil || err.Error() != "system is required" {
		t.Errorf("a nameless system actor: %v", err)
	}
}
