// The check that GitHub sign-in uses the GitHub App's own client ID.

package repocreds

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/logctx"
)

// ClientIDMismatch is GitHub sign-in using a client ID other than the GitHub App's own: the
// sign-in token then reaches none of the App's installations, so no workspace can link one.
type ClientIDMismatch struct {
	App    string // the App's client ID, from GET /app
	SignIn string // the client ID GitHub sign-in uses
}

func (e *ClientIDMismatch) Error() string {
	app, signIn := ClientIDPrefixes(e.App, e.SignIn)
	return fmt.Sprintf("GitHub sign-in uses client ID %s, not the GitHub App's own client ID %s", signIn, app)
}

// ClientIDPrefixes shortens two different client IDs to the shortest prefixes, at least
// eight characters, that still tell them apart; a cut one ends in "…".
func ClientIDPrefixes(a, b string) (string, string) {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	n = max(n+1, 8)
	cut := func(s string) string {
		if len(s) <= n {
			return s
		}
		return s[:n] + "…"
	}
	return cut(a), cut(b)
}

// CheckAppClientID asks GitHub for app's client ID: a *ClientIDMismatch when sign-in's
// clientID is another, any other error when GitHub could not be asked.
func CheckAppClientID(ctx context.Context, app GitHubApp, clientID string) error {
	id, err := app.ClientID(ctx)
	if err != nil {
		return err
	}
	if id != clientID {
		return &ClientIDMismatch{App: id, SignIn: clientID}
	}
	return nil
}

// The client ID check's states, as GET /installation reports them.
const (
	StateMatch    = "match"
	StateMismatch = "mismatch"
	StateUnknown  = "unknown"
)

// clientRecheck is how long an unanswered client ID check waits before it asks GitHub again.
const clientRecheck = time.Minute

// ClientCheck keeps whether sign-in uses the GitHub App's client ID, asking GitHub again,
// at most once a clientRecheck, while it is unknown.
type ClientCheck struct {
	app      GitHubApp
	clientID string
	logger   zerolog.Logger
	log      logctx.Func // picks the logger of the request the check runs for
	now      func() time.Time

	mu       sync.Mutex
	state    string
	mismatch *ClientIDMismatch
	next     time.Time // when an unknown state may ask GitHub again
}

// NewClientCheck returns the check of sign-in's clientID against app's; verified says the
// start-up check already found them the same. log picks the logger of the request the outcome
// is logged for; nil logs with logger.
func NewClientCheck(app GitHubApp, clientID string, verified bool, logger zerolog.Logger, log logctx.Func) *ClientCheck {
	k := &ClientCheck{app: app, clientID: clientID, logger: logger, log: log, now: time.Now, state: StateUnknown}
	if verified {
		k.state = StateMatch
	}
	return k
}

// Result returns the check's state, asking GitHub first, for as long as ctx lets it, when it is
// unknown and due.
func (k *ClientCheck) Result(ctx context.Context) (string, *ClientIDMismatch) {
	k.mu.Lock()
	if k.state != StateUnknown || k.now().Before(k.next) {
		defer k.mu.Unlock()
		return k.state, k.mismatch
	}
	k.next = k.now().Add(clientRecheck)
	k.mu.Unlock()

	err := CheckAppClientID(ctx, k.app, k.clientID)
	k.mu.Lock()
	defer k.mu.Unlock()
	var mm *ClientIDMismatch
	switch {
	case err == nil:
		k.state = StateMatch
		k.log.Of(ctx, &k.logger).Info().Msg("GitHub sign-in uses the GitHub App's client ID")
	case errors.As(err, &mm):
		k.state, k.mismatch = StateMismatch, mm
		k.log.Of(ctx, &k.logger).Error().Err(err).Msg("no workspace can link a GitHub App installation; see docs/modes.md")
	default:
		k.log.Of(ctx, &k.logger).Debug().Err(err).Msg("GitHub App client ID check failed; asking again later")
	}
	return k.state, k.mismatch
}
