// The GitHub App installation a workspace links.

package core

// Installation is the GitHub App installation linked to a workspace. It holds no secret: the
// server trades the App's key for a short-lived installation token each time it needs one.
type Installation struct {
	ID        int64  `json:"installationId"`
	Account   string `json:"account"` // the GitHub user or organization it is installed on
	CreatedAt string `json:"createdAt"`
}

// MaxInstallationAccount bounds an installation's account login.
const MaxInstallationAccount = 100
