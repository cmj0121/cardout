// The GitHub App and its installation tokens, kept in memory and paused while GitHub rate-limits them.

package repocreds

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/cmj0121/cardout/internal/gitsrc"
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

// appTokenSlack renews an installation token this long before it expires.
const appTokenSlack = 5 * time.Minute

// AppTokens keeps, in memory only, one live token per installation with the repositories it
// covers. A token is never stored, logged or returned.
type AppTokens struct {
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

// NewAppTokens returns the tokens of app's installations, none minted yet.
func NewAppTokens(app GitHubApp) *AppTokens {
	return &AppTokens{app: app, now: time.Now, cache: map[int64]appToken{}, mint: map[int64]*sync.Mutex{}, paused: map[int64]time.Time{}}
}

// ForRepo returns installation id's token when it covers fullName ("owner/name").
func (t *AppTokens) ForRepo(ctx context.Context, id int64, fullName string) (token string, covered bool, err error) {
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
			t.Forget(id)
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
func (t *AppTokens) mintToken(ctx context.Context, id int64) (appToken, error) {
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

// Pause stops every read and write through installation id until until (appPauseDefault from now
// when zero): GitHub's rate limit on it holds back its own repositories only.
func (t *AppTokens) Pause(id int64, until time.Time) {
	if until.IsZero() {
		until = t.now().Add(appPauseDefault)
	}
	t.mu.Lock()
	if until.After(t.paused[id]) {
		t.paused[id] = until
	}
	t.mu.Unlock()
}

// PausedUntil is when installation id's pause ends; zero when it is not paused.
func (t *AppTokens) PausedUntil(id int64) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	until, ok := t.paused[id]
	if ok && !t.now().Before(until) {
		delete(t.paused, id)
		return time.Time{}
	}
	return until
}

// Forget drops installation id's token, so its next use reads the covered repositories again.
func (t *AppTokens) Forget(id int64) {
	t.mu.Lock()
	delete(t.cache, id)
	t.mu.Unlock()
}
