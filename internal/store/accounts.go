// The GitHub accounts that sign in and their sessions.

package store

import (
	"context"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// Accounts is the signed-in GitHub accounts: their sessions and the tokens GitHub granted them.
type Accounts interface {
	// SignIn upserts the account with its new token and opens a session for ttl; it returns the cookie value.
	SignIn(ctx context.Context, a core.GitHubAccount, ttl time.Duration) (string, error)
	// Session is the session of cookie; NotFound when missing or expired.
	Session(ctx context.Context, cookie string) (core.Session, error)
	// SessionToken is the token of the session's account; NotFound as Session.
	SessionToken(ctx context.Context, cookie string) (string, error)
	// SignOut ends the session; forgetToken also deletes the account, its sessions and its repo links. Idempotent.
	SignOut(ctx context.Context, cookie string, forgetToken bool) error
	// AccountGrant is the stored token of the GitHub account login with its refresh token and
	// expiries; NotFound when there is no such account.
	AccountGrant(ctx context.Context, login string) (core.AccountGrant, error)
	// SetAccountGrant replaces login's grant with g when its stored refresh token is still
	// prevRefresh; renewed is false, and nothing changes, when another renewal or a sign-in
	// came first. NotFound when there is no such account.
	SetAccountGrant(ctx context.Context, login, prevRefresh string, g core.AccountGrant) (renewed bool, err error)
	// OwnerLogin is the login and user id of the newest session admitted under ownerEmail
	// (case-insensitive); "" and 0 when none.
	OwnerLogin(ctx context.Context, ownerEmail string) (string, int64, error)
}
