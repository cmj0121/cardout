// The GitHub accounts that sign in, their sessions, and the users they are kept as.

package store

import (
	"context"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// Accounts is the signed-in GitHub accounts: their sessions and the tokens GitHub granted them.
type Accounts interface {
	// SignIn upserts the account with its new token, records its user (see Users) and opens a
	// session for ttl; it returns the cookie value. Forbidden for a deactivated user.
	SignIn(ctx context.Context, a core.GitHubAccount, ttl time.Duration) (string, error)
	// SignInNew is SignIn that also reports whether this sign-in is the user's first: nobody,
	// not even an account from before user ids, was known by them before it.
	SignInNew(ctx context.Context, a core.GitHubAccount, ttl time.Duration) (cookie string, first bool, err error)
	// Session is the session of cookie; NotFound when missing or expired.
	Session(ctx context.Context, cookie string) (core.Session, error)
	// SessionToken is the token of the session's account; NotFound as Session.
	SessionToken(ctx context.Context, cookie string) (string, error)
	// SignOut ends the session; forgetToken also deletes the account, its sessions and its repo links. Idempotent.
	SignOut(ctx context.Context, cookie string, forgetToken bool) error
	// AccountGrant is the stored token of the GitHub account login with its refresh token and
	// expiries; NotFound when there is no such account or its user is deactivated.
	AccountGrant(ctx context.Context, login string) (core.AccountGrant, error)
	// SetAccountGrant replaces login's grant with g when its stored refresh token is still
	// prevRefresh; renewed is false, and nothing changes, when another renewal or a sign-in
	// came first. NotFound when there is no such account. A deactivated user's grant is still
	// replaced, as the renewal has spent the refresh token it replaces.
	SetAccountGrant(ctx context.Context, login, prevRefresh string, g core.AccountGrant) (renewed bool, err error)
	// OwnerLogin is the login and user id of the newest session admitted under ownerEmail
	// (case-insensitive); "" and 0 when none.
	OwnerLogin(ctx context.Context, ownerEmail string) (string, int64, error)
}

// Users is everyone who has signed in, by GitHub user id, whether they are deactivated, and the
// user ids the CardOut admins are pinned to. A user outlives their account, which SignOut may forget.
type Users interface {
	// UserState reports whether user, signing in as login, signed in before (an account of login
	// from before user ids counts) and whether they are deactivated.
	UserState(ctx context.Context, user int64, login string) (core.UserState, error)
	// OwnerUsers returns the ids of the users whose last sign-in was admitted under ownerEmail
	// (case-insensitive), in order; none for "".
	OwnerUsers(ctx context.Context, ownerEmail string) ([]int64, error)
	// DeactivateUser ends user's sessions and, until ReactivateUser, refuses their sign-in, their
	// agent tokens and the repositories borrowing their token. NotFound when they never signed in;
	// nothing changes when they already are deactivated. Who may be deactivated is the caller's check.
	DeactivateUser(ctx context.Context, user int64) (core.User, error)
	// ReactivateUser undoes DeactivateUser, all but the ended sessions. NotFound when they never
	// signed in; nothing changes when they already are active.
	ReactivateUser(ctx context.Context, user int64) (core.User, error)
	// EndSessions ends user's sessions and returns how many were live. NotFound when they never signed in.
	EndSessions(ctx context.Context, user int64) (int, error)
	// AgentTokenLive fails with NotFound once agent token id no longer authenticates (see
	// AgentTokens.AgentTokenAuth), for a call that outlasts its authentication.
	AgentTokenLive(ctx context.Context, id int64) error
	// AccountUser returns the GitHub user id of the account that last signed in as login
	// (case-insensitive); 0 when none is kept, or it is from before user ids.
	AccountUser(ctx context.Context, login string) (int64, error)
	// AdminPins returns the GitHub user id each pinned admin login, in lower case, stands for.
	AdminPins(ctx context.Context) (map[string]int64, error)
	// SetAdminPin pins login to user, replacing an earlier pin.
	SetAdminPin(ctx context.Context, login string, user int64) error
	// DropAdminPin removes login's pin. Idempotent.
	DropAdminPin(ctx context.Context, login string) error
}
