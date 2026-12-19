// Bridges to the package's internals for its external tests.

package httpapi

import "time"

const (
	AppSetupPath    = appSetupPath
	InstallsPerUser = installsPerUser
	CloseMergedText = closeMergedText
	MaxImportBody   = maxImportBody
)

type ImportResult = importResult

var (
	IssueCard    = issueCard
	IssueSummary = issueSummary
)

// SetAlertNow sets the clock of the alert test's repeat limit and returns the one it replaced.
func SetAlertNow(now func() time.Time) func() time.Time {
	old := alertNow
	alertNow = now
	return old
}

// SetGitHubTimeout sets the cap on one GitHub call of the repo picker and returns the one it replaced.
func SetGitHubTimeout(d time.Duration) time.Duration {
	old := githubTimeout
	githubTimeout = d
	return old
}
