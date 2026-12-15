// The CardOut admins: the logins CARDOUT_ADMINS lists, each pinned to the GitHub user id it stands for.

package auth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// pinTimeout bounds all of Pin's GitHub reads together, so a GitHub that does not answer holds
// the server's start up no longer.
const pinTimeout = 5 * time.Second

// Admins knows the CardOut admins by GitHub user id, as a login can be renamed and then taken by
// someone else. The pins are cached in memory: one process, the leader, serves at a time. A nil
// *Admins lists no logins.
type Admins struct {
	logins []string // lower case, each once
	st     store.Users
	api    gitsrc.GitHubAPI // nil without one
	logger zerolog.Logger

	mu      sync.RWMutex
	pins    map[string]int64 // login -> user id
	waiting map[string]bool  // logins their first sign-in pins, as GitHub named no id to Pin
}

// NewAdmins knows the admins by logins, none of which is an admin before Pin; without any the
// server's owner is the admin.
func NewAdmins(logins []string, st store.Users, api gitsrc.GitHubAPI, logger zerolog.Logger) *Admins {
	a := &Admins{st: st, api: api, logger: logger, pins: map[string]int64{}, waiting: map[string]bool{}}
	for _, l := range logins {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" && !slices.Contains(a.logins, l) {
			a.logins = append(a.logins, l)
		}
	}
	return a
}

// Pin reads the stored pins at start, drops those of logins no longer listed and pins each listed
// login that has none to the id GitHub gives for it. A login GitHub does not know, or that it
// cannot answer for (a rate limit, a timeout, the network), is not pinned until a later start
// finds it, unless it is an enterprise's managed user (see managedUser), whom GitHub may hide. For
// one of those the id of the account stored here under the login is pinned, or else the login
// waits for its first sign-in. Another login's stored account may have renamed away and its login
// been taken since, so it never stands in for GitHub's answer. It fails only with the store.
func (a *Admins) Pin(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	pins, err := a.st.AdminPins(ctx)
	if err != nil {
		return fmt.Errorf("read the admin pins: %w", err)
	}
	for _, login := range slices.Sorted(maps.Keys(pins)) {
		if slices.Contains(a.logins, login) {
			a.pins[login] = pins[login]
			continue
		}
		if err := a.st.DropAdminPin(ctx, login); err != nil {
			return fmt.Errorf("drop the pin of admin %s: %w", login, err)
		}
		a.logger.Info().Str("login", login).Int64("user", pins[login]).Msg("admin pin dropped: the login is no longer listed")
	}
	lookup, cancel := context.WithTimeout(ctx, pinTimeout)
	defer cancel()
	for _, login := range a.logins {
		if _, ok := a.pins[login]; ok {
			continue
		}
		if err := a.resolve(ctx, lookup, login); err != nil {
			return err
		}
	}
	return nil
}

// resolve pins login as Pin describes; lookup bounds the GitHub read. The caller holds a.mu.
func (a *Admins) resolve(ctx, lookup context.Context, login string) error {
	stored, err := a.st.AccountUser(ctx, login)
	if err != nil {
		return fmt.Errorf("read the account of admin %s: %w", login, err)
	}
	user, err := a.lookUp(lookup, login)
	if err == nil {
		if stored != 0 && stored != user {
			a.logger.Warn().Str("login", login).Int64("user", user).Int64("stored_user", stored).
				Msg("the account stored under an admin's login is another GitHub user; the one GitHub names is the admin")
		}
		return a.pin(ctx, login, user, "github")
	}
	re, ok := errors.AsType[*gitsrc.ReadError](err)
	notFound := ok && re.Reason == gitsrc.ReasonNotFound
	switch {
	case !managedUser(login) && notFound:
		a.logger.Warn().Str("login", login).Msg("GitHub has no account of this admin login: no one is admin by it until a later start finds one")
		return nil
	case !managedUser(login):
		a.logger.Error().Err(err).Str("login", login).Msg("GitHub did not answer for an admin login: no one is admin by it until a later start pins it")
		return nil
	}
	why := "GitHub did not answer for an admin login, an enterprise's managed user"
	if notFound {
		why = "GitHub shows no account of this admin login, which it may hide as an enterprise's managed user"
	}
	if stored != 0 {
		a.logger.Warn().Err(err).Str("login", login).Msg(why + "; using the account stored here")
		return a.pin(ctx, login, stored, "stored account")
	}
	a.logger.Warn().Err(err).Str("login", login).Msg(why + "; its first sign-in is the admin")
	a.waiting[login] = true
	return nil
}

// managedUser reports whether login is of an enterprise's managed user, name_shortcode. GitHub may
// answer a read without a token that there is no such account, so one may be pinned at its first
// sign-in. Only the enterprise that owns the shortcode can create such a login: the operator must
// get the shortcode right, and the log names the user id pinned.
func managedUser(login string) bool { return strings.Contains(login, "_") }

// lookUp asks GitHub for login's user id.
func (a *Admins) lookUp(ctx context.Context, login string) (int64, error) {
	if a.api == nil {
		return 0, errors.New("no GitHub API configured")
	}
	u, err := a.api.UserByLogin(ctx, "", login)
	return u.ID, err
}

// pin stores and caches that login is user, which source named. The caller holds a.mu.
func (a *Admins) pin(ctx context.Context, login string, user int64, source string) error {
	if err := a.st.SetAdminPin(ctx, login, user); err != nil {
		return fmt.Errorf("pin admin %s: %w", login, err)
	}
	a.pins[login] = user
	delete(a.waiting, login)
	a.logger.Info().Str("login", login).Int64("user", user).Str("source", source).Msg("admin pinned to a GitHub user id")
	return nil
}

// Lists reports whether any admin login is configured; without one Is falls back to the owner.
func (a *Admins) Lists() bool { return a != nil && len(a.logins) > 0 }

// Is reports whether who is a CardOut admin: pinned by user id, or with no logins listed the
// server's owner.
func (a *Admins) Is(who reqctx.Caller) bool {
	if a == nil || len(a.logins) == 0 {
		return who.Owner
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.pinned(who.ID)
}

// pinned reports whether a listed login is pinned to user. The caller holds a.mu.
func (a *Admins) pinned(user int64) bool {
	for _, id := range a.pins {
		if id == user {
			return true
		}
	}
	return false
}

// SignedIn reports whether user, signing in as login, is a listed admin, pinning a login that
// waits for its first sign-in. Another user who holds an admin's login is none, and is logged, as
// is a listed login that start left unpinned.
func (a *Admins) SignedIn(ctx context.Context, user int64, login string) (admin bool, err error) {
	if a == nil || len(a.logins) == 0 {
		return false, nil
	}
	login = strings.ToLower(login)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.waiting[login] {
		if err := a.pin(ctx, login, user, "first sign-in"); err != nil {
			return false, err
		}
	}
	if a.pinned(user) {
		return true, nil
	}
	if _, ok := a.pins[login]; !ok && slices.Contains(a.logins, login) {
		reqctx.Log(ctx, &a.logger).Warn().Str("login", login).Int64("user", user).
			Msg("an admin's login signs in, but is not pinned to a GitHub user: it stays unpinned until a start finds it on GitHub")
		return false, nil
	}
	if slices.Contains(a.logins, login) {
		reqctx.Log(ctx, &a.logger).Warn().Str("login", login).Int64("user", user).Int64("pinned_user", a.pins[login]).
			Msg("an account holding an admin's login signs in, but is not the GitHub user pinned as the admin")
	}
	return false, nil
}
