// Bridges to the package's internals for its external tests.

package httpapi

import "time"

const (
	AppSetupPath    = appSetupPath
	CloseMergedText = closeMergedText
	MaxImportBody   = maxImportBody
)

type ImportResult = importResult

var (
	IssueCard    = issueCard
	IssueSummary = issueSummary
)

// SetGitHubTimeout sets the cap on one GitHub call of the repo picker and returns the one it replaced.
func SetGitHubTimeout(d time.Duration) time.Duration {
	old := githubTimeout
	githubTimeout = d
	return old
}
