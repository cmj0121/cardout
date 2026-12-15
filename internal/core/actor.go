// Who acts on the board: humans, agents and the system.

package core

// Actor is who did something: a human, an agent or the system.
type Actor struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Member is the login of the member whose agent token the agent acted with; "" otherwise.
	Member string `json:"member,omitempty"`
	// Token is the pick token an agent presents on a holder action; it is never stored or serialised.
	Token string `json:"-"`
}

// System is the actor of server-side work such as the merge check.
var System = Actor{Kind: "system", Name: "merge-check"}

// AgentActor validates an agent actor and trims its name.
func AgentActor(by Actor) (Actor, error) {
	if by.Kind != "agent" {
		return by, Errorf(Invalid, "only an agent can do this")
	}
	name, err := RequireText(by.Name, "agent", MaxAgentName)
	return Actor{Kind: "agent", Name: name}, err
}

// WorkerActor validates an agent or system actor and trims its name.
func WorkerActor(by Actor) (Actor, error) {
	if by.Kind != "agent" && by.Kind != "system" {
		return by, Errorf(Invalid, "only an agent can do this")
	}
	name, err := RequireText(by.Name, by.Kind, MaxAgentName)
	return Actor{Kind: by.Kind, Name: name}, err
}

// Person reports whether by is a person acting in their own name: a human, not an agent token
// acting on its member's behalf (which carries the member).
func (by Actor) Person() bool { return by.Kind == "human" && by.Member == "" }
