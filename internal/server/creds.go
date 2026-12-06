package server

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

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

// repoCreds picks the token a repository reads and writes issues with: the token of the
// installation linked to its workspace when that covers it, else its own token, else the one it
// borrows from a member's sign-in. On a server with many workspaces, a workspace that linked an
// installation borrows no sign-in at all.
type repoCreds struct {
	st  store.Store
	app *appTokens // nil without a GitHub App
}

// token returns the token for repository hash at u; "" reads anonymously. A failure of the
// App is a *gitsrc.ReadError; any other error is the stored token's.
func (r *repoCreds) token(ctx context.Context, hash string, u store.RepoURL) (string, error) {
	token, _, err := r.tokenOf(ctx, hash, u)
	return token, err
}

// tokenOf is token with the installation the token is from; 0 for any other token. While that
// installation is paused by a rate limit it answers rate_limited without calling GitHub.
func (r *repoCreds) tokenOf(ctx context.Context, hash string, u store.RepoURL) (string, int64, error) {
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
		case store.CodeOf(err) != store.NotFound:
			return "", 0, err
		}
	}
	token, err := r.st.RepoToken(ctx, hash)
	if err != nil || token == "" || !linked || !r.st.MultiWorkspace() {
		return token, 0, err
	}
	repo, err := findRepo(ctx, r.st, hash)
	if err != nil {
		return "", 0, err
	}
	if repo.TokenSource == store.TokenFromLogin {
		return "", 0, nil
	}
	return token, 0, nil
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
