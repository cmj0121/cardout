// The signed-in accounts' tokens repositories borrow, renewed before they expire.

package repocreds

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/app/logctx"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

const (
	accountTokenSlack     = 5 * time.Minute  // renew a signed-in account's expiring token this long before it expires
	accountRefreshTimeout = 20 * time.Second // caps one renewal at GitHub with storing its answer
)

// RefreshFunc trades refreshToken for a new token at GitHub's token endpoint.
type RefreshFunc func(ctx context.Context, refreshToken string) (*oauth2.Token, error)

// AccountTokens renews the expiring tokens (a GitHub App's user tokens) of the signed-in accounts
// repositories borrow. One renewal of an account runs at a time, and a request that waited on it
// reads the token it stored: GitHub sees one refresh, as a refresh voids the refresh token it used.
// A token without an expiry is used as it is. A token is never logged or returned.
type AccountTokens struct {
	st      store.Accounts
	refresh RefreshFunc
	now     func() time.Time
	logger  zerolog.Logger
	log     logctx.Func // picks the logger of the request a renewal runs for

	mu    sync.Mutex // guards locks only; never held across a call to GitHub
	locks map[string]*sync.Mutex
}

// NewAccountTokens returns the renewal of the accounts in st through refresh. log picks the
// logger of the request a renewal is logged for; nil logs with logger.
func NewAccountTokens(st store.Accounts, refresh RefreshFunc, logger zerolog.Logger, log logctx.Func) *AccountTokens {
	return &AccountTokens{st: st, refresh: refresh, now: time.Now, logger: logger, log: log, locks: map[string]*sync.Mutex{}}
}

// fresh returns login's token, renewed first when it expires within accountTokenSlack.
func (a *AccountTokens) fresh(ctx context.Context, login string) (string, error) {
	return a.get(ctx, login, "")
}

// renew returns a token of login other than stale, which GitHub refused: the one another renewal
// stored meanwhile, else a new one.
func (a *AccountTokens) renew(ctx context.Context, login, stale string) (string, error) {
	return a.get(ctx, login, stale)
}

// get is fresh when stale is "", else renew.
func (a *AccountTokens) get(ctx context.Context, login, stale string) (string, error) {
	a.mu.Lock()
	l := a.locks[login]
	if l == nil {
		l = &sync.Mutex{}
		a.locks[login] = l
	}
	a.mu.Unlock()
	l.Lock()
	defer l.Unlock()
	g, err := a.st.AccountGrant(ctx, login)
	if err != nil {
		return "", err
	}
	now := a.now()
	if stale == "" && (g.TokenExpiry.IsZero() || now.Add(accountTokenSlack).Before(g.TokenExpiry)) {
		return g.Token, nil
	}
	if stale != "" && g.Token != stale {
		return g.Token, nil
	}
	// usable is whether g.Token may still work: it is not the one GitHub refused, nor expired.
	usable := stale == "" && now.Before(g.TokenExpiry)
	if g.RefreshToken == "" || (!g.RefreshExpiry.IsZero() && !now.Before(g.RefreshExpiry)) {
		return g.Token, nil
	}
	token, err := a.trade(ctx, login, g, usable, now)
	if err != nil {
		return "", err
	}
	// the account may have been deactivated or forgotten while GitHub answered: the new grant is
	// stored, as the old one is spent, but its token is not handed out
	if _, err := a.st.AccountGrant(ctx, login); err != nil {
		return "", err
	}
	return token, nil
}

// trade renews login's grant g at GitHub, stores the new one and returns its token; usable is
// whether g's token still answers when GitHub does not.
func (a *AccountTokens) trade(ctx context.Context, login string, g core.AccountGrant, usable bool, now time.Time) (string, error) {
	// GitHub spends the refresh token as it answers: a caller giving up must not lose the new one.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), accountRefreshTimeout)
	defer cancel()
	tok, err := a.refresh(rctx, g.RefreshToken)
	if err != nil {
		return a.refused(ctx, login, g, usable, err)
	}
	next := core.AccountGrant{Token: tok.AccessToken, RefreshToken: tok.RefreshToken, TokenExpiry: tok.Expiry, RefreshExpiry: RefreshExpiry(tok, now)}
	renewed, err := a.st.SetAccountGrant(rctx, login, g.RefreshToken, next)
	if err != nil {
		a.log.Of(ctx, &a.logger).Error().Err(err).Str("login", login).Msg("renewed github token not stored")
		return next.Token, nil
	}
	if !renewed { // a sign-in stored a newer grant meanwhile
		if g, err = a.st.AccountGrant(ctx, login); err != nil {
			return "", err
		}
		return g.Token, nil
	}
	a.log.Of(ctx, &a.logger).Info().Str("login", login).Msg("github token renewed")
	return next.Token, nil
}

// refused handles a failed renewal of login's grant g. When GitHub turned the refresh token
// down, it is dropped, so the account is not tried again until its next sign-in, and the token
// answers auth unless usable; when another server or a sign-in stored a new grant meanwhile, its
// token answers. Any other failure answers network unless the token is usable.
func (a *AccountTokens) refused(ctx context.Context, login string, g core.AccountGrant, usable bool, cause error) (string, error) {
	re, ok := errors.AsType[*oauth2.RetrieveError](cause)
	if ok && (re.Response == nil || re.Response.StatusCode < 500) {
		dropped, err := a.st.SetAccountGrant(ctx, login, g.RefreshToken, core.AccountGrant{Token: g.Token, TokenExpiry: g.TokenExpiry})
		if err != nil {
			return "", err
		}
		if !dropped {
			if g, err = a.st.AccountGrant(ctx, login); err != nil {
				return "", err
			}
			return g.Token, nil
		}
		a.log.Of(ctx, &a.logger).Warn().Str("login", login).Str("error", re.ErrorCode).Msg("github refused the refresh token: sign in again")
		if usable {
			return g.Token, nil
		}
		return "", &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	ev := a.log.Of(ctx, &a.logger).Warn().Str("login", login)
	if ok {
		ev = ev.Int("status", re.Response.StatusCode)
	} else {
		ev = ev.Err(cause)
	}
	ev.Msg("github token renewal failed")
	if usable {
		return g.Token, nil
	}
	return "", &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
}

// RefreshExpiry is when tok's refresh token expires, from GitHub's refresh_token_expires_in
// seconds counted from now; zero when tok does not say.
func RefreshExpiry(tok *oauth2.Token, now time.Time) time.Time {
	var secs int64
	switch v := tok.Extra("refresh_token_expires_in").(type) {
	case float64:
		secs = int64(v)
	case string:
		secs, _ = strconv.ParseInt(v, 10, 64)
	}
	if secs <= 0 || tok.RefreshToken == "" {
		return time.Time{}
	}
	return now.Add(time.Duration(secs) * time.Second)
}
