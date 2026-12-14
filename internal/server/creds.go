package server

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

// GitHubApp is the GitHub App the server reads installed repositories and guards their pull
// requests through; *gitsrc.App is the real one.
type GitHubApp interface {
	// Slug names the App's install page.
	Slug(ctx context.Context) (string, error)
	// ClientID returns the App's OAuth client ID, which GitHub sign-in must use.
	ClientID(ctx context.Context) (string, error)
	// InstallationToken creates a short-lived token of installation id.
	InstallationToken(ctx context.Context, id int64) (gitsrc.InstallationToken, error)
	// InstallationRepos lists the full names of the repositories an installation token reaches.
	InstallationRepos(ctx context.Context, token string) ([]string, error)
	// PullRequest reads a pull request of fullName with an installation token.
	PullRequest(ctx context.Context, token, fullName string, number int) (gitsrc.PullRequest, error)
	// PullFiles lists the files a pull request of fullName changes with an installation token.
	PullFiles(ctx context.Context, token, fullName string, number int) ([]gitsrc.PullFile, error)
	// SetCommitStatus sets a status on commit sha of fullName with an installation token.
	SetCommitStatus(ctx context.Context, token, fullName, sha string, st gitsrc.CommitStatus) error
}

// WithGitHubApp enables the GitHub App: workspaces link an installation of app, and the
// repositories it covers read with its tokens. webhookSecret verifies its webhooks.
func WithGitHubApp(app GitHubApp, webhookSecret string) Option {
	return func(o *options) { o.app, o.webhookSecret = app, webhookSecret }
}

// appTokenSlack renews an installation token this long before it expires.
const appTokenSlack = 5 * time.Minute

// appTokens keeps, in memory only, one live token per installation with the repositories it
// covers. A token is never stored, logged or returned.
type appTokens struct {
	app GitHubApp
	now func() time.Time

	mu     sync.Mutex // guards the maps only; never held across a call to GitHub
	cache  map[int64]appToken
	mint   map[int64]*sync.Mutex // installation id -> held while its token is minted
	paused map[int64]time.Time   // installation id -> when GitHub's rate limit on it ends
}

type appToken struct {
	token   string
	expires time.Time
	repos   map[string]bool // lower-cased owner/name
}

func newAppTokens(app GitHubApp) *appTokens {
	return &appTokens{app: app, now: time.Now, cache: map[int64]appToken{}, mint: map[int64]*sync.Mutex{}, paused: map[int64]time.Time{}}
}

// forRepo returns installation id's token when it covers fullName ("owner/name").
func (t *appTokens) forRepo(ctx context.Context, id int64, fullName string) (token string, covered bool, err error) {
	t.mu.Lock()
	mint := t.mint[id]
	if mint == nil {
		mint = &sync.Mutex{}
		t.mint[id] = mint
	}
	t.mu.Unlock()
	mint.Lock()
	defer mint.Unlock()
	t.mu.Lock()
	tok, ok := t.cache[id]
	t.mu.Unlock()
	if !ok || !t.now().Add(appTokenSlack).Before(tok.expires) {
		var err error
		if tok, err = t.mintToken(ctx, id); err != nil {
			t.forget(id)
			return "", false, err
		}
		t.mu.Lock()
		t.cache[id] = tok
		t.mu.Unlock()
	}
	if !tok.repos[strings.ToLower(fullName)] {
		return "", false, nil
	}
	return tok.token, true, nil
}

// mintToken creates a token of installation id with the repositories it covers.
func (t *appTokens) mintToken(ctx context.Context, id int64) (appToken, error) {
	it, err := t.app.InstallationToken(ctx, id)
	if err != nil {
		return appToken{}, err
	}
	names, err := t.app.InstallationRepos(ctx, it.Token)
	if err != nil {
		return appToken{}, err
	}
	tok := appToken{token: it.Token, expires: it.ExpiresAt, repos: map[string]bool{}}
	for _, n := range names {
		tok.repos[strings.ToLower(n)] = true
	}
	return tok, nil
}

// appPauseDefault is how long an installation pauses after a rate limit that names no end.
const appPauseDefault = time.Minute

// pause stops every read and write through installation id until until (appPauseDefault from now
// when zero): GitHub's rate limit on it holds back its own repositories only.
func (t *appTokens) pause(id int64, until time.Time) {
	if until.IsZero() {
		until = t.now().Add(appPauseDefault)
	}
	t.mu.Lock()
	if until.After(t.paused[id]) {
		t.paused[id] = until
	}
	t.mu.Unlock()
}

// pausedUntil is when installation id's pause ends; zero when it is not paused.
func (t *appTokens) pausedUntil(id int64) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	until, ok := t.paused[id]
	if ok && !t.now().Before(until) {
		delete(t.paused, id)
		return time.Time{}
	}
	return until
}

// forget drops installation id's token, so its next use reads the covered repositories again.
func (t *appTokens) forget(id int64) {
	t.mu.Lock()
	delete(t.cache, id)
	t.mu.Unlock()
}

// credStore is what picking a repository's token reads of the store.
type credStore interface {
	store.RepoLister
	MultiWorkspace() bool
	RepoToken(ctx context.Context, hash string) (string, error)
	RepoWorkspace(ctx context.Context, hash string) (int64, error)
	WorkspaceInstallation(ctx context.Context, workspace int64) (core.Installation, error)
}

// repoCreds picks the token a repository reads and writes issues with: the token of the
// installation linked to its workspace when that covers it, else its own token, else the one it
// borrows from a member's sign-in. On a server with many workspaces, a workspace that linked an
// installation borrows no sign-in at all.
type repoCreds struct {
	st       credStore
	app      *appTokens     // nil without a GitHub App
	accounts *accountTokens // nil without GitHub sign-in
}

// token returns the token for repository hash at u; "" reads anonymously. A failure of the
// App is a *gitsrc.ReadError; any other error is the stored token's.
func (r *repoCreds) token(ctx context.Context, hash string, u core.RepoURL) (string, error) {
	token, _, err := r.tokenOf(ctx, hash, u)
	return token, err
}

// tokenOf is token with the installation the token is from; 0 for any other token. While that
// installation is paused by a rate limit it answers rate_limited without calling GitHub.
func (r *repoCreds) tokenOf(ctx context.Context, hash string, u core.RepoURL) (string, int64, error) {
	linked := false
	if r.app != nil && u.GitHub && u.Owner != "" {
		ws, err := r.st.RepoWorkspace(ctx, hash)
		if err != nil {
			return "", 0, err
		}
		inst, err := r.st.WorkspaceInstallation(ctx, ws)
		switch {
		case err == nil:
			if until := r.app.pausedUntil(inst.ID); !until.IsZero() {
				return "", inst.ID, &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited, Until: until}
			}
			tok, covered, err := r.app.forRepo(ctx, inst.ID, u.Owner+"/"+u.Name)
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
	}
	token, err := r.st.RepoToken(ctx, hash)
	if err != nil || token == "" {
		return token, 0, err
	}
	if linked && r.st.MultiWorkspace() {
		repo, err := store.FindRepo(ctx, r.st, hash)
		if err != nil {
			return "", 0, err
		}
		if repo.TokenSource == core.TokenFromLogin {
			return "", 0, nil
		}
		return token, 0, nil
	}
	login, err := r.loginOf(ctx, hash)
	if err != nil || login == "" {
		return token, 0, err
	}
	token, err = r.accounts.fresh(ctx, login)
	return token, 0, err
}

// rateLimited pauses installation inst when cause is GitHub's rate limit on its token.
func (r *repoCreds) rateLimited(inst int64, cause error) {
	if r.app == nil || inst == 0 {
		return
	}
	if e, ok := errors.AsType[*gitsrc.ReadError](cause); ok && e.Reason == gitsrc.ReasonRateLimited {
		r.app.pause(inst, e.Until)
	}
}

const (
	accountTokenSlack     = 5 * time.Minute  // renew a signed-in account's expiring token this long before it expires
	accountRefreshTimeout = 20 * time.Second // caps one renewal at GitHub with storing its answer
)

// refreshFunc trades refreshToken for a new token at GitHub's token endpoint.
type refreshFunc func(ctx context.Context, refreshToken string) (*oauth2.Token, error)

// accountTokens renews the expiring tokens (a GitHub App's user tokens) of the signed-in accounts
// repositories borrow. One renewal of an account runs at a time, and a request that waited on it
// reads the token it stored: GitHub sees one refresh, as a refresh voids the refresh token it used.
// A token without an expiry is used as it is. A token is never logged or returned.
type accountTokens struct {
	st      store.Accounts
	refresh refreshFunc
	now     func() time.Time
	logger  zerolog.Logger

	mu    sync.Mutex // guards locks only; never held across a call to GitHub
	locks map[string]*sync.Mutex
}

func newAccountTokens(st store.Accounts, refresh refreshFunc, logger zerolog.Logger) *accountTokens {
	return &accountTokens{st: st, refresh: refresh, now: time.Now, logger: logger, locks: map[string]*sync.Mutex{}}
}

// fresh returns login's token, renewed first when it expires within accountTokenSlack.
func (a *accountTokens) fresh(ctx context.Context, login string) (string, error) {
	return a.get(ctx, login, "")
}

// renew returns a token of login other than stale, which GitHub refused: the one another renewal
// stored meanwhile, else a new one.
func (a *accountTokens) renew(ctx context.Context, login, stale string) (string, error) {
	return a.get(ctx, login, stale)
}

func (a *accountTokens) get(ctx context.Context, login, stale string) (string, error) {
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
	// GitHub spends the refresh token as it answers: a caller giving up must not lose the new one.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), accountRefreshTimeout)
	defer cancel()
	tok, err := a.refresh(rctx, g.RefreshToken)
	if err != nil {
		return a.refused(ctx, login, g, usable, err)
	}
	next := core.AccountGrant{Token: tok.AccessToken, RefreshToken: tok.RefreshToken, TokenExpiry: tok.Expiry, RefreshExpiry: refreshExpiry(tok, now)}
	renewed, err := a.st.SetAccountGrant(rctx, login, g.RefreshToken, next)
	if err != nil {
		reqLog(ctx, &a.logger).Error().Err(err).Str("login", login).Msg("renewed github token not stored")
		return next.Token, nil
	}
	if !renewed { // a sign-in stored a newer grant meanwhile
		if g, err = a.st.AccountGrant(ctx, login); err != nil {
			return "", err
		}
		return g.Token, nil
	}
	reqLog(ctx, &a.logger).Info().Str("login", login).Msg("github token renewed")
	return next.Token, nil
}

// refused handles a failed renewal of login's grant g. When GitHub turned the refresh token
// down, it is dropped, so the account is not tried again until its next sign-in, and the token
// answers auth unless usable; when another server or a sign-in stored a new grant meanwhile, its
// token answers. Any other failure answers network unless the token is usable.
func (a *accountTokens) refused(ctx context.Context, login string, g core.AccountGrant, usable bool, cause error) (string, error) {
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
		reqLog(ctx, &a.logger).Warn().Str("login", login).Str("error", re.ErrorCode).Msg("github refused the refresh token: sign in again")
		if usable {
			return g.Token, nil
		}
		return "", &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	ev := reqLog(ctx, &a.logger).Warn().Str("login", login)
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

// refreshExpiry is when tok's refresh token expires, from GitHub's refresh_token_expires_in
// seconds counted from now; zero when tok does not say.
func refreshExpiry(tok *oauth2.Token, now time.Time) time.Time {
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

// loginOf is the GitHub account whose token repository hash borrows; "" when it reads with
// another token or there is no renewal to do.
func (r *repoCreds) loginOf(ctx context.Context, hash string) (string, error) {
	if r.accounts == nil {
		return "", nil
	}
	repo, err := store.FindRepo(ctx, r.st, hash)
	if err != nil || repo.TokenSource != core.TokenFromLogin {
		return "", err
	}
	return repo.TokenLogin, nil
}

// renewLogin returns a new token for repository hash when it read with stale, a borrowed sign-in
// token GitHub refused; ok is false when there is none to try.
func (r *repoCreds) renewLogin(ctx context.Context, hash, stale string) (token string, ok bool) {
	login, err := r.loginOf(ctx, hash)
	if err != nil || login == "" {
		return "", false
	}
	token, err = r.accounts.renew(ctx, login, stale)
	return token, err == nil && token != "" && token != stale
}
