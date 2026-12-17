// Package repocreds picks the credential a repository is read and written with — the token of
// the GitHub App installation linked to its workspace, its own token, or one borrowed from a
// member's sign-in — and keeps the GitHub App those tokens come from.
package repocreds

import (
	"context"
	"errors"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

// Store is what picking a repository's token reads of the store.
type Store interface {
	store.RepoLister
	MultiWorkspace() bool
	RepoToken(ctx context.Context, hash string) (string, error)
	RepoWorkspace(ctx context.Context, hash string) (int64, error)
	WorkspaceInstallation(ctx context.Context, workspace int64) (core.Installation, error)
}

// Picker picks the token a repository reads and writes issues with: the token of the
// installation linked to its workspace when that covers it, else its own token, else the one it
// borrows from a member's sign-in. On a server with many workspaces, a workspace that linked an
// installation borrows no sign-in at all.
type Picker struct {
	st       Store
	app      *AppTokens     // nil without a GitHub App
	accounts *AccountTokens // nil without GitHub sign-in
}

// New returns a Picker over st; app is nil without a GitHub App, accounts without GitHub sign-in.
func New(st Store, app *AppTokens, accounts *AccountTokens) *Picker {
	return &Picker{st: st, app: app, accounts: accounts}
}

// TokenOf returns the token for repository hash at u, "" to read anonymously, and the
// installation the token is from, 0 for any other token. While that installation is paused by a
// rate limit it answers rate_limited without calling GitHub. A failure of the App is a
// *gitsrc.ReadError, and a repository no CardOut admin approved answers not_approved before any
// token is fetched; any other error is the stored token's.
func (r *Picker) TokenOf(ctx context.Context, hash string, u core.RepoURL) (string, int64, error) {
	repo, err := r.approved(ctx, hash)
	if err != nil {
		return "", 0, err
	}
	linked := false
	if r.app != nil && u.GitHub && u.Owner != "" {
		ws, err := r.st.RepoWorkspace(ctx, hash)
		if err != nil {
			return "", 0, err
		}
		inst, err := r.st.WorkspaceInstallation(ctx, ws)
		switch {
		case err == nil:
			if until := r.app.PausedUntil(inst.ID); !until.IsZero() {
				return "", inst.ID, &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited, Until: until}
			}
			tok, covered, err := r.app.ForRepo(ctx, inst.ID, u.Owner+"/"+u.Name)
			if err != nil {
				return "", 0, err
			}
			if covered {
				return tok, inst.ID, nil
			}
			linked = true
		case core.CodeOf(err) != core.NotFound:
			return "", 0, err
		}
		// read again, as its source may have changed while GitHub was asked
		if repo, err = r.approved(ctx, hash); err != nil {
			return "", 0, err
		}
	}
	// the source is read before the token: were it read after, an account deactivated in between
	// would no longer count as one the token is borrowed from, and its token would pass unchecked
	borrowed := repo.TokenSource == core.TokenFromLogin
	if repo.TokenSource == core.TokenNone || borrowed && linked && r.st.MultiWorkspace() {
		return "", 0, nil
	}
	token, err := r.st.RepoToken(ctx, hash)
	if err != nil || token == "" || !borrowed || r.accounts == nil {
		return token, 0, err
	}
	token, err = r.accounts.fresh(ctx, repo.TokenLogin)
	if core.CodeOf(err) == core.NotFound {
		// deactivated or forgotten since the repository was read: it borrows nothing any more
		return "", 0, nil
	}
	return token, 0, err
}

// approved returns repository hash, or not_approved when no CardOut admin approved it.
func (r *Picker) approved(ctx context.Context, hash string) (core.Repo, error) {
	repo, err := store.FindRepo(ctx, r.st, hash)
	if err != nil {
		return core.Repo{}, err
	}
	return repo, core.CheckReview(hash, repo.Review)
}

// RateLimited pauses installation inst when cause is GitHub's rate limit on its token.
func (r *Picker) RateLimited(inst int64, cause error) {
	if r.app == nil || inst == 0 {
		return
	}
	if e, ok := errors.AsType[*gitsrc.ReadError](cause); ok && e.Reason == gitsrc.ReasonRateLimited {
		r.app.Pause(inst, e.Until)
	}
}

// loginOf is the GitHub account whose token repository hash borrows; "" when it reads with
// another token or there is no renewal to do.
func (r *Picker) loginOf(ctx context.Context, hash string) (string, error) {
	if r.accounts == nil {
		return "", nil
	}
	repo, err := store.FindRepo(ctx, r.st, hash)
	if err != nil || repo.TokenSource != core.TokenFromLogin {
		return "", err
	}
	return repo.TokenLogin, nil
}

// RenewLogin returns a new token for repository hash when it read with stale, a borrowed sign-in
// token GitHub refused; ok is false when there is none to try.
func (r *Picker) RenewLogin(ctx context.Context, hash, stale string) (token string, ok bool) {
	login, err := r.loginOf(ctx, hash)
	if err != nil || login == "" {
		return "", false
	}
	token, err = r.accounts.renew(ctx, login, stale)
	return token, err == nil && token != "" && token != stale
}
