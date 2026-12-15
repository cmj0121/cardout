// GitHub accounts and the browser sessions they sign in with.

package core

import "time"

// GitHubAccount is a signed-in GitHub user and the OAuth token SignIn seals for it. OwnerEmail
// is the verified owner email a service-mode sign-in admitted it under ("" otherwise); it is
// stored on the new session, not the account.
type GitHubAccount struct {
	UserID                        int64 // GitHub's numeric user id, which a rename keeps
	Login, Name, AvatarURL, Token string
	OwnerEmail                    string
	// RefreshToken renews an expiring Token (a GitHub App's user token); "" when Token does not
	// expire. TokenExpiry and RefreshExpiry are zero when unknown or never.
	RefreshToken               string
	TokenExpiry, RefreshExpiry time.Time
}

// AccountGrant is a GitHub account's stored token with what renews it; see GitHubAccount.
// It is for the server's own GitHub calls only: never logged or returned.
type AccountGrant struct {
	Token, RefreshToken        string
	TokenExpiry, RefreshExpiry time.Time
}

// User is someone who has signed in, kept by GitHub's user id once their account is forgotten.
type User struct {
	UserID        int64   `json:"userId"` // 0 = unidentified: an account from before user ids
	Login         string  `json:"login"`
	Name          string  `json:"name"` // "" once the account was forgotten
	AvatarURL     string  `json:"avatarUrl"`
	FirstSignInAt *string `json:"firstSignInAt"` // null: before sign-in times were kept
	LastSignInAt  *string `json:"lastSignInAt"`
	DeactivatedAt *string `json:"deactivatedAt"` // null while active
	DeactivatedBy *string `json:"deactivatedBy"`
	Sessions      int     `json:"sessions"`    // live
	AgentTokens   int     `json:"agentTokens"` // live, in every workspace; while deactivated, those a reactivation restores
}

// UserState is what a sign-in asks about who is signing in: whether they signed in before, and
// whether they are deactivated.
type UserState struct{ Known, Deactivated bool }

// Session is a signed-in browser session; it never carries the token.
type Session struct {
	UserID    int64     `json:"userId"` // 0 for an account signed in before user ids were kept
	Login     string    `json:"login"`
	Name      string    `json:"name"`
	AvatarURL string    `json:"avatarUrl"`
	ExpiresAt time.Time `json:"expiresAt"`
	// OwnerEmail is the verified owner email the session was admitted under; "" when none.
	OwnerEmail string `json:"-"`
}
