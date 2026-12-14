// A card's agent and model: their form, and which agent may pick the card.

package core

import (
	"regexp"
	"slices"
	"strings"
)

// The shapes of a card's agent name prefix and model.
var (
	cardAgentPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	modelPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]*$`)
)

// CheckCardAgent lower-cases a card's agent name prefix; blank clears it (nil).
func CheckCardAgent(agent *string) (*string, error) {
	if agent == nil || strings.TrimSpace(*agent) == "" {
		return nil, nil
	}
	a := strings.ToLower(strings.TrimSpace(*agent))
	if err := CheckLength(a, "agent", MaxCardAgent); err != nil {
		return nil, err
	}
	if !cardAgentPattern.MatchString(a) {
		return nil, Errorf(Invalid, "agent must start with a letter and hold only letters, digits and -")
	}
	return &a, nil
}

// CheckCardModel trims a card's model; blank clears it (nil).
func CheckCardModel(model *string) (*string, error) {
	if model == nil || strings.TrimSpace(*model) == "" {
		return nil, nil
	}
	m := strings.TrimSpace(*model)
	if err := CheckLength(m, "model", MaxModel); err != nil {
		return nil, err
	}
	if !modelPattern.MatchString(m) {
		return nil, Errorf(Invalid, "model must start with a letter or digit and hold only letters, digits and . _ : / @ [ ] -")
	}
	return &m, nil
}

// CheckModel trims model and checks it as a card's model: "" stays "", else invalid when malformed.
func CheckModel(model string) (string, error) {
	m, err := CheckCardModel(&model)
	if m == nil {
		return "", err
	}
	return *m, err
}

// CheckAssign normalises a new card's agent and model.
func CheckAssign(agent, model *string) (*string, *string, error) {
	a, err := CheckCardAgent(agent)
	if err != nil {
		return nil, nil, err
	}
	m, err := CheckCardModel(model)
	return a, m, err
}

// AgentMatches reports whether the agent named name may pick a card assigned to agent:
// any agent when agent is nil, else one whose name starts with it, ignoring case.
func AgentMatches(agent *string, name string) bool {
	return agent == nil || strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), *agent)
}

// ModelMatches reports whether an agent that reports running on reported may pick a card for model:
// any model when model is nil, else one whose tokens hold model's tokens in a row, ignoring case.
// Tokens split on - _ : / @ [ ] and keep the dot, so opus matches claude-opus-5-5 but gpt-5 not gpt-5.1.
func ModelMatches(model *string, reported string) bool {
	if model == nil {
		return true
	}
	want, got := modelTokens(*model), modelTokens(reported)
	for i := 0; i+len(want) <= len(got); i++ {
		if slices.Equal(got[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

// modelTokens splits a model name into its lower-case tokens.
func modelTokens(m string) []string {
	return strings.FieldsFunc(strings.ToLower(strings.TrimSpace(m)), func(r rune) bool {
		return strings.ContainsRune("-_:/@[]", r)
	})
}
