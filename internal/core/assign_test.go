// Tests of agent and model matching.

package core

import (
	"strings"
	"testing"
)

func TestAgentMatches(t *testing.T) {
	for _, tc := range []struct {
		agent *string
		name  string
		want  bool
	}{
		{nil, "anyone", true},
		{new("claude"), "claude", true},
		{new("claude"), "claude-q5h8d-6", true},
		{new("claude"), " Claude-1 ", true},
		{new("claude"), "codex-1", false},
		{new("claude-q5h8d"), "claude-q5h8d-6", true},
		{new("claude-q5h8d"), "claude-other-1", false},
	} {
		if got := AgentMatches(tc.agent, tc.name); got != tc.want {
			t.Errorf("AgentMatches(%v, %q) = %v, want %v", tc.agent, tc.name, got, tc.want)
		}
	}
}

func TestModelMatches(t *testing.T) {
	for _, tc := range []struct {
		model    *string
		reported string
		want     bool
	}{
		{nil, "", true},
		{nil, "anything", true},
		{new("opus"), "", false},
		{new("opus"), "claude-opus-5-5", true},
		{new("opus-5"), "claude-opus-5-5[1m]", true},
		{new("Opus"), " CLAUDE-OPUS-5-5 ", true},
		{new("claude-opus-5-5"), "claude-opus-5-5", true},
		{new("opus-5-5"), "claude-opus-5", false},
		{new("opus-5"), "claude-5-opus", false},
		{new("gpt-5"), "gpt-5-mini", true},
		{new("gpt-5-mini"), "gpt-5", false},
		{new("o3"), "o3-mini", true},
		{new("o3-mini"), "o3", false},
		{new("gpt-5"), "gpt-5.1", false},
		{new("gpt-5.1"), "openai/gpt-5.1-codex", true},
		{new("codex"), "gpt-5-codex", true},
		{new("grok-4"), "xai:grok-4@latest", true},
		{new("grok-4"), "grok-40", false},
		{new("sonnet"), "claude-opus-5-5", false},
		{new("1m"), "claude-opus-5-5[1m]", true},
	} {
		if got := ModelMatches(tc.model, tc.reported); got != tc.want {
			t.Errorf("ModelMatches(%q, %q) = %v, want %v", deref(tc.model), tc.reported, got, tc.want)
		}
	}
}

func TestCheckAssign(t *testing.T) {
	for _, tc := range []struct {
		name              string
		agent, model      *string
		wantAgent, wantMd string
		code              Code
	}{
		{name: "none"},
		{name: "blank clears", agent: new("  "), model: new("")},
		{name: "normalised", agent: new(" Claude-Code "), model: new(" opus "), wantAgent: "claude-code", wantMd: "opus"},
		{name: "model keeps case", model: new("Claude-Opus-5[1m]"), wantMd: "Claude-Opus-5[1m]"},
		{name: "agent with a space", agent: new("claude code"), code: Invalid},
		{name: "agent starts with a digit", agent: new("1claude"), code: Invalid},
		{name: "agent too long", agent: new(strings.Repeat("a", MaxCardAgent+1)), code: Invalid},
		{name: "model with a space", model: new("gpt 5"), code: Invalid},
		{name: "model starts with a dash", model: new("-opus"), code: Invalid},
		{name: "model too long", model: new(strings.Repeat("m", MaxModel+1)), code: Invalid},
	} {
		a, m, err := CheckAssign(tc.agent, tc.model)
		if CodeOf(err) != tc.code {
			t.Errorf("%s: err = %v, want code %q", tc.name, err, tc.code)
			continue
		}
		if deref(a) != tc.wantAgent || deref(m) != tc.wantMd {
			t.Errorf("%s: got agent %q model %q", tc.name, deref(a), deref(m))
		}
		if (a == nil) != (tc.wantAgent == "") || (m == nil) != (tc.wantMd == "") {
			t.Errorf("%s: a cleared value must be nil", tc.name)
		}
	}
}

func TestCheckModel(t *testing.T) {
	if m, err := CheckModel(""); m != "" || err != nil {
		t.Errorf(`CheckModel("") = %q, %v`, m, err)
	}
	if m, err := CheckModel(" sonnet "); m != "sonnet" || err != nil {
		t.Errorf("CheckModel trims: %q, %v", m, err)
	}
	if m, err := CheckModel("bad model"); m != "" || CodeOf(err) != Invalid {
		t.Errorf("CheckModel(bad) = %q, %v", m, err)
	}
}
