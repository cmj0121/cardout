// Card statuses, the moves between them and how a goal derives its own.

package core

// Statuses are every status a card may show, in board order.
var Statuses = []string{"initial", "queued", "planning", "processing", "verifying", "merged", "closed", "blocked"}

// Pickable are the statuses an agent may pick a task or bug in.
var Pickable = []string{"queued", "planning", "processing", "verifying"}

// OpenStatuses are the statuses that are not final: not merged, closed or blocked.
var OpenStatuses = []string{"initial", "queued", "planning", "processing", "verifying"}

// HolderMoves are the status moves a holder may make with SetStatus.
var HolderMoves = map[string]string{
	"queued":     "planning",
	"planning":   "processing",
	"processing": "verifying",
	"verifying":  "processing",
}

// DeriveStatus is an epic's or story's status from its children's statuses (D4): verifying once
// every child has ended and one merged, so its own acceptance criteria are checked next.
func DeriveStatus(children []string) string {
	if len(children) == 0 {
		return "initial"
	}
	done, merged, started := true, false, false
	for _, st := range children {
		done = done && (st == "merged" || st == "closed")
		merged = merged || st == "merged"
		started = started || st != "initial"
	}
	switch {
	case done && merged:
		return "verifying"
	case done:
		return "closed"
	case started:
		return "queued"
	}
	return "initial"
}

// GoalStatus is an epic's or story's status from its children's derived status and its own
// stored one: a stored merged or blocked outcome of a goal verification replaces verifying.
func GoalStatus(derived, stored string) string {
	if derived == "verifying" && (stored == "merged" || stored == "blocked") {
		return stored
	}
	return derived
}

// LegacyDeriveStatus is derive before goal verification: merged once every child ended and one merged.
func LegacyDeriveStatus(children []string) string {
	st := DeriveStatus(children)
	if st == "verifying" {
		return "merged"
	}
	return st
}
