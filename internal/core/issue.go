// The GitHub issues cards are imported from and synced to.

package core

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Issue is the GitHub issue a card is linked to.
type Issue struct {
	Number int        `json:"number"`
	URL    string     `json:"url"`
	Sync   *SyncState `json:"sync,omitempty"` // the last sync attempt's failure; absent while the sync is healthy
}

// IssuePending marks a card that is to get a GitHub issue and has none yet.
type IssuePending struct {
	Sync *SyncState `json:"sync,omitempty"` // the last create's failure; absent until one fails
}

// SyncState is a failing sync of a card to its GitHub issue, or a failing create of that issue.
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

// IssueCreate is a card waiting for its GitHub issue.
type IssueCreate struct {
	Card      Card
	Workspace int64 // the id of the workspace owning the card's repository
	Nonce     string
	TriedAt   *time.Time // set when an earlier create may have succeeded
	Attempts  int        // failed attempts in a row so far
}

// NewIssue is one GitHub issue to import as an initial card.
type NewIssue struct {
	Issue
	Type, Subject, Summary string
	MarkerKey, MarkerNonce string    // from the issue's marker (see ParseIssueMarker); "" without one
	CreatedAt              time.Time // when GitHub created the issue; see IssueMayBeCreated
}

// IssueImport is what ImportIssues did.
type IssueImport struct {
	Imported []Card `json:"imported"` // the new cards, in rank order; never nil
	Skipped  int    `json:"skipped"`  // issues already linked to a card of the repository, or created for one
	// Linked are the keys of the cards that were waiting for one of the skipped issues and now link to it.
	Linked []string `json:"-"`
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

// IssueMarker is the last line of the body of the issue created for card key. Its nonce keeps an
// outsider's issue from being taken for the card's.
func IssueMarker(key, nonce string) string {
	return fmt.Sprintf("<!-- cardout:%s:%s -->", key, nonce)
}

// IssueCreateMargin is how long before a create was started its issue may seem to have been
// created: the clocks of GitHub and of this server differ.
const IssueCreateMargin = 5 * time.Minute

// IssueMayBeCreated reports whether an issue created at createdAt may come from the create a card
// started at triedAt. The marker of an older issue was copied into it by someone else.
func IssueMayBeCreated(createdAt, triedAt time.Time) bool {
	return !createdAt.Before(triedAt.Add(-IssueCreateMargin))
}

// issueMarkerPattern is a line IssueMarker writes.
var issueMarkerPattern = regexp.MustCompile(`^<!-- cardout:(CO-[0-9A-F]{8}-[1-9][0-9]*):([0-9a-f]{32}) -->$`)

// ParseIssueMarker returns the card key and nonce of the marker ending an issue body; ok is false
// when its last non-blank line is not one.
func ParseIssueMarker(body string) (key, nonce string, ok bool) {
	body = strings.TrimSpace(body)
	line := body[strings.LastIndex(body, "\n")+1:]
	m := issueMarkerPattern.FindStringSubmatch(line)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}
