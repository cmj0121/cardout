// The repository and the shapes that create, edit and read it.

package core

import "time"

// Repo is a repository; its token is never present.
type Repo struct {
	Hash          string  `json:"hash"`
	Name          string  `json:"name"`
	NextID        int     `json:"nextId"`
	URL           *string `json:"url"` // null for legacy repos
	HasToken      bool    `json:"hasToken"`
	TokenSource   string  `json:"tokenSource"`   // TokenNone | TokenFromRepo | TokenFromLogin; never the token or the login
	DefaultBranch *string `json:"defaultBranch"` // discovered remotely; null until first read
	ReadStatus    string  `json:"readStatus"`    // "unknown" | "ok" | "unreadable" | "no_url"
	LastReadError *string `json:"lastReadError"`
	LastReadAt    *string `json:"lastReadAt"`
	RulesHash     *string `json:"rulesHash"`           // repo.hash in the last-read yaml; null when the file is missing or has no hash
	LastCheckAt   *string `json:"lastCheckAt"`         // last merge-check read; null when never checked or not readable
	NextCheckAt   *string `json:"nextCheckAt"`         // LastCheckAt + the rules' merge interval; null with LastCheckAt
	RulesFile     *string `json:"rulesFile"`           // RulesFilePresent | RulesFileMissing on the default branch at the last read; null until read
	RulesSource   *string `json:"rulesSource"`         // SourceRemote | SourceAgent of the rules in force; null when none were synced
	RulesSyncedBy *string `json:"rulesSyncedBy"`       // who synced the rules in force: an agent name, or merge-check for a remote read
	RulesSyncedAt *string `json:"rulesSyncedAt"`       // when the rules in force were synced
	Workspace     string  `json:"workspace,omitempty"` // the slug of the workspace owning the repo; "" for the default one
	NeedsRelink   bool    `json:"needsRelink"`         // a workspace import brought it in with no token and no installation; cleared by the first successful read

	// LinkDeactivated is true while the GitHub account the repo borrows from is deactivated: its
	// token is not used (TokenSource is TokenNone) and the link may be replaced.
	LinkDeactivated bool `json:"linkDeactivated"`

	Review string `json:"review"` // ReviewPending | ReviewApproved | ReviewRejected

	// ReviewRequested is true in the answer of the CreateRepo or UpdateRepo that itself made the repo
	// ReviewPending, not in any read of it.
	ReviewRequested bool `json:"-"`

	TokenLogin string     `json:"-"` // the GitHub account whose token the repo borrows, deactivated or not; "" = none
	CursorSHA  string     `json:"-"` // last scanned commit; "" = none
	CursorAt   *time.Time `json:"-"`
	CheckAt    *time.Time `json:"-"` // last remote read (last_check_at); nil = never
}

// Whether a CardOut admin has approved a repo; one that was never reviewed is approved.
const (
	ReviewPending  = "pending"
	ReviewApproved = "approved"
	ReviewRejected = "rejected"
)

// Where a repo's token comes from.
const (
	TokenNone      = "none"  // no token: public reads only
	TokenFromRepo  = "repo"  // the repo's own token, set in Repo setup
	TokenFromLogin = "login" // borrowed from a signed-in GitHub account; a new sign-in renews it
)

// Read statuses of a repo; ReadNoURL is derived for a repo without a URL.
const (
	ReadUnknown    = "unknown"
	ReadOK         = "ok"
	ReadUnreadable = "unreadable"
	ReadNoURL      = "no_url"
)

// RepoRead records one remote read; an empty DefaultBranch keeps the stored value.
// The cursor is CursorSHA and CursorAt together: both set replace it, both empty keep it, one alone is Invalid.
// An empty RulesFile keeps the stored value.
type RepoRead struct {
	Status, Error, DefaultBranch, CursorSHA string
	CursorAt                                *time.Time
	RulesFile                               string
}

// Whether the last remote read found .cardout.yaml on the default branch.
const (
	RulesFilePresent = "present"
	RulesFileMissing = "missing"
)

// CheckReview returns nil for an approved repository and a NotApproved error, saying why, for
// repository hash in any other review state.
func CheckReview(hash, review string) error {
	switch review {
	case ReviewApproved:
		return nil
	case ReviewRejected:
		return Errorf(NotApproved, "repository %s was rejected by a CardOut admin", hash)
	}
	return Errorf(NotApproved, "repository %s waits for a CardOut admin's approval", hash)
}

// NewRepo creates a repo; the hash is always generated.
type NewRepo struct {
	// Workspace owns the repo, and its URL must be free within it; 0 = the context's workspace
	// (InWorkspace), else DefaultWorkspace.
	Workspace int64
	URL       string  // required, parsed by ParseRepoURL
	Name      string  // "" -> DisplayName()
	Token     *string // github.com only; nil = none; non-nil with a nil box -> Invalid "set CARDOUT_SECRET to store a token"
	// TokenLogin links a GitHub account whose current token the repo reads with; github.com only,
	// mutually exclusive with Token, must name an existing account.
	TokenLogin *string
	// Pending starts the repo as ReviewPending, requested by the context's audit actor; false = ReviewApproved.
	Pending bool
}

// RepoPatch edits a repo; a false Set* field is unchanged.
type RepoPatch struct {
	SetURL   bool
	URL      string // set the URL only when it is NULL (a legacy repo); changing a URL that is set -> Invalid
	SetName  bool
	Name     string // blank -> the URL's DisplayName(); a repo without a URL -> Invalid
	SetToken bool
	Token    *string // nil clears the token; either way a linked account is unlinked
	// SetTokenLogin links the GitHub account TokenLogin to a github.com repo without a token of
	// its own: a repo with its own token, or linked to another account -> Conflict, unless that
	// account is deactivated; relinking the same account is a no-op. Not with SetToken.
	SetTokenLogin bool
	TokenLogin    string
	// Pending turns the repo ReviewPending, requested by the context's audit actor, when the patch
	// gives it its first URL; any other patch ignores it and keeps the state. A repo that is not
	// approved turns ReviewPending with its first URL whatever Pending says.
	Pending bool
	// CheckedURL is the URL the repo had, "" for none, when the patch's credential was checked
	// against it: another URL by now -> Conflict, as an import may have replaced the repo. nil =
	// whatever URL it has.
	CheckedURL *string
}
