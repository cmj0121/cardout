// The overview of every repository's tasks and bugs.

package core

// OverviewStatuses are the statuses RepoOverview counts, in board order then blocked:
// initial (to triage) and merged (to close) are the human's ends of the flow.
var OverviewStatuses = []string{"initial", "queued", "planning", "processing", "verifying", "merged", "blocked"}

// RepoOverview is one repository's tasks and bugs at a glance.
type RepoOverview struct {
	Hash    string           `json:"hash"`
	Name    string           `json:"name"`
	Counts  map[string]int   `json:"counts"`  // every OverviewStatuses key, 0 when none
	Blocked []BlockedSummary `json:"blocked"` // never nil; rank order
}

// BlockedSummary is a blocked task or bug with the reason of its last move to blocked.
type BlockedSummary struct {
	Key     string  `json:"key"`
	Subject string  `json:"subject"`
	Reason  string  `json:"reason"` // "" when no move to blocked is recorded
	At      *string `json:"at"`     // null when no move to blocked is recorded
}
