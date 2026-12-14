// The GitHub issues cards are imported from and synced to.

package core

import "net/url"

// Issue is the GitHub issue a card is linked to.
type Issue struct {
	Number int        `json:"number"`
	URL    string     `json:"url"`
	Sync   *SyncState `json:"sync,omitempty"` // the last sync attempt's failure; absent while the sync is healthy
}

// SyncState is a failing sync of a card to its GitHub issue.
type SyncState struct {
	Error    string `json:"error"`    // why the last attempt failed; never a token
	Attempts int    `json:"attempts"` // failed attempts in a row
	NextAt   string `json:"nextAt"`   // when the next attempt is due
}

// IssueSync is one card's pending sync to its linked GitHub issue: the events after its sync cursor.
type IssueSync struct {
	Key, Repo string
	Workspace int64 // the id of the workspace owning Repo
	Issue     Issue
	Attempts  int         // failed attempts in a row so far
	Events    []SyncEvent // in order; never empty
}

// SyncEvent is an activity event with its position in the activity log.
type SyncEvent struct {
	Seq int64
	Event
}

// NewIssue is one GitHub issue to import as an initial card.
type NewIssue struct {
	Issue
	Type, Subject, Summary string
}

// IssueImport is what ImportIssues did.
type IssueImport struct {
	Imported []Card `json:"imported"` // the new cards, in rank order; never nil
	Skipped  int    `json:"skipped"`  // issues already linked to a card of the repository
}

// MaxIssues bounds one ImportIssues call.
const MaxIssues = 5000

// CheckIssue rejects an issue whose number is not positive or whose URL is not an https URL with a host.
func CheckIssue(i Issue) (Issue, error) {
	if i.Number <= 0 {
		return i, Errorf(Invalid, "issue number must be positive")
	}
	u, err := RequireText(i.URL, "issue url", MaxPR)
	if err != nil {
		return i, err
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return i, Errorf(Invalid, "issue url must be an https URL")
	}
	return Issue{Number: i.Number, URL: u}, nil
}
