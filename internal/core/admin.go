// What a CardOut admin reads of the whole server: its users, repositories, workspaces and plans.
// None of it holds a token, a card, an owner's email address or the text of a repository's rules.

package core

// Page sizes of the admin lists, and the longest search they take, in characters.
const (
	DefaultAdminPage = 50
	MaxAdminPage     = 200
	MaxAdminSearch   = 200
)

// States a list of users is filtered by.
const (
	UserActive      = "active"
	UserDeactivated = "deactivated"
)

// AdminQuery picks a page of an admin list. Each list reads the filters it has; "" filters nothing.
type AdminQuery struct {
	Search    string // kept in the row's names, ignoring case; %, _ and \ stand for themselves
	State     string // users: UserActive | UserDeactivated
	Workspace string // repositories: the slug of the workspace owning them
	Status    string // repositories: a read status
	Repo      string // repositories: the hash of the only one
	Review    string // repositories: ReviewPending | ReviewApproved | ReviewRejected
	Limit     int    // DefaultAdminPage when 0 or less, MaxAdminPage at most
	Offset    int
}

// AdminOverview counts what the server holds.
type AdminOverview struct {
	Users struct {
		Total       int `json:"total"` // the unidentified ones too
		Deactivated int `json:"deactivated"`
	} `json:"users"`
	Workspaces struct {
		Total    int `json:"total"`
		Grace    int `json:"grace"`
		ReadOnly int `json:"readOnly"`
	} `json:"workspaces"`
	Repos struct {
		Total      int `json:"total"`
		Unreadable int `json:"unreadable"`
	} `json:"repos"`
	PendingRepos int `json:"pendingRepos"` // waiting for a CardOut admin's review
	Cards        int `json:"cards"`
	Sessions     int `json:"sessions"`    // live
	AgentTokens  int `json:"agentTokens"` // live, as User's
}

// UserDetail is a user with what deactivating them reaches.
type UserDetail struct {
	User
	Workspaces []UserWorkspace `json:"workspaces"` // the ones they are a member of
	Borrowing  []BorrowingRepo `json:"borrowing"`  // reading with their sign-in, or, while they are deactivated, again once they are not
}

// UserWorkspace is a workspace a user is a member of.
type UserWorkspace struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
	Role string `json:"role"`
	// SoleOwner is true when no other owner of it is active: without this user nobody owns it.
	SoleOwner bool `json:"soleOwner"`
}

// BorrowingRepo is a repository that reads with a user's sign-in.
type BorrowingRepo struct {
	Hash      string `json:"hash"`
	Name      string `json:"name"`
	Workspace string `json:"workspace"` // its slug
}

// AdminRepo is what a CardOut admin sees of a repository of any workspace. The fields are Repo's,
// but Workspace names the default workspace too.
type AdminRepo struct {
	Hash            string  `json:"hash"`
	Name            string  `json:"name"`
	URL             *string `json:"url"`
	Workspace       string  `json:"workspace"`
	ReadStatus      string  `json:"readStatus"`
	LastReadError   *string `json:"lastReadError"`
	LastCheckAt     *string `json:"lastCheckAt"`
	TokenSource     string  `json:"tokenSource"`
	LinkDeactivated bool    `json:"linkDeactivated"`
	Review          string  `json:"review"`

	// Who asked for the review and who decided, and when; null for what never happened.
	ReviewRequestedBy *string `json:"reviewRequestedBy"`
	ReviewRequestedAt *string `json:"reviewRequestedAt"`
	ReviewedBy        *string `json:"reviewedBy"`
	ReviewedAt        *string `json:"reviewedAt"`
}

// AdminWorkspace is a workspace with its plan, usage and owners.
type AdminWorkspace struct {
	WorkspacePlan
	Name      string   `json:"name"`
	CreatedAt string   `json:"createdAt"`
	Owners    []string `json:"owners"` // their logins
}

// AdminPlan is a plan with how many workspaces are on it.
type AdminPlan struct {
	Plan
	Builtin    bool `json:"builtin"` // SetPlan cannot change it
	Workspaces int  `json:"workspaces"`
}
