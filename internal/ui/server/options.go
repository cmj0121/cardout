// The options of New and Run, and the public URL they take.

package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

// DefaultWorkspacesPerUser is how many workspaces one login may own outside service mode when
// WithWorkspaces is not given.
const DefaultWorkspacesPerUser = 3

// DefaultWorkspaces is how many workspaces one login may own when WithWorkspaces is not given:
// none in service mode, where registration is closed until the operator opens it, else
// DefaultWorkspacesPerUser.
func DefaultWorkspaces(service bool) int {
	if service {
		return 0
	}
	return DefaultWorkspacesPerUser
}

// Option configures New.
type Option func(*options)

type options struct {
	publicURL  string
	reader     gitsrc.Reader
	mergeLoop  context.Context
	mergeWG    *sync.WaitGroup
	auth       *auth.Config
	githubAPI  gitsrc.GitHubAPI
	drain      *reqctx.Drain
	service    *auth.ServiceConfig
	workspaces *int         // how many workspaces one login may own; nil = DefaultWorkspaces
	admins     *auth.Admins // nil leaves it to the owner
	alerts     *adminalert.Notifier
	repoReview bool // a new repository waits for a CardOut admin
	limits     ops.RateLimits
	// requireSession makes the API need a session outside service mode
	requireSession bool
	// noLocalOwner stops a loopback request being the owner outside service mode
	noLocalOwner bool

	app           repocreds.GitHubApp // nil without a GitHub App
	webhookSecret string
	appClientOK   bool // the start-up check found sign-in on the App's own client ID
	workerShare   int  // background jobs of a kind one workspace runs at a time; 0 = fairpool.DefaultShare

	counters *ops.Counters // nil = counters of the server's own, which nothing moves
}

// WithDrain makes the server report and honour d.
func WithDrain(d *reqctx.Drain) Option {
	return func(o *options) { o.drain = d }
}

// WithAuth enables GitHub sign-in with cfg; without it the board has no sign-in and
// every write acts as local.
func WithAuth(cfg auth.Config) Option {
	return func(o *options) { o.auth = &cfg }
}

// WithRequireSession makes every /api/v1 request outside service mode need a board session, so a
// local process without one no longer acts as local; it needs WithAuth.
func WithRequireSession() Option {
	return func(o *options) { o.requireSession = true }
}

// WithGitHubAPI sets the GitHub API that sign-in, the repo picker and, with WithMergeCheck,
// the issue sync go through.
func WithGitHubAPI(api gitsrc.GitHubAPI) Option {
	return func(o *options) { o.githubAPI = api }
}

// WithMergeCheck makes New start the scheduled merge check, the workspaces' plan settling and,
// with WithGitHubAPI, the issue sync, which run until ctx is done. A non-nil wg is done when they have returned, so the
// caller can wait before closing the store.
func WithMergeCheck(ctx context.Context, wg *sync.WaitGroup) Option {
	return func(o *options) { o.mergeLoop, o.mergeWG = ctx, wg }
}

// WithWorkerShare sets how many merge checks, and how many issue syncs, one workspace runs at a
// time; n below 1 keeps fairpool.DefaultShare.
func WithWorkerShare(n int) Option {
	return func(o *options) { o.workerShare = n }
}

// WithGitHubApp enables the GitHub App: workspaces link an installation of app, and the
// repositories it covers read with its tokens. webhookSecret verifies its webhooks.
func WithGitHubApp(app repocreds.GitHubApp, webhookSecret string) Option {
	return func(o *options) { o.app, o.webhookSecret = app, webhookSecret }
}

// WithAppClientVerified records that the start-up check found sign-in on the GitHub App's own
// client ID; without it the server checks again when the board reads the installation.
func WithAppClientVerified() Option {
	return func(o *options) { o.appClientOK = true }
}

// WithReader sets the Reader the server reads repositories through. Without it
// every remote read is unsupported, so no repository can be imported.
func WithReader(rd gitsrc.Reader) Option {
	return func(o *options) { o.reader = rd }
}

// WithPublicURL sets the origin used in robots.txt, the sitemaps and canonical
// links; u must come from ParsePublicURL. Empty keeps the request Host. Passed
// to Run it enables public mode: any listen address, and u's host allowed.
func WithPublicURL(u string) Option {
	return func(o *options) { o.publicURL = u }
}

// WithService enables service mode with cfg; pass it to both New and Run.
func WithService(cfg auth.ServiceConfig) Option {
	return func(o *options) { o.service = &cfg }
}

// WithWorkspaces sets how many workspaces one login may own; 0 turns creating them off, but for
// the CardOut admins WithAdmins lists.
func WithWorkspaces(perUser int) Option {
	return func(o *options) { n := max(perUser, 0); o.workspaces = &n }
}

// WithAdmins sets the CardOut admins, whom the caller has pinned: they alone define plans and put
// workspaces on them. Without it the server's owner does.
func WithAdmins(a *auth.Admins) Option {
	return func(o *options) { o.admins = a }
}

// WithAlerts makes the server tell the CardOut admins, through n, of admin sign-ins, new users
// and repositories, repositories to review, and deactivations; service mode only, like the admin panel.
func WithAlerts(n *adminalert.Notifier) Option {
	return func(o *options) { o.alerts = n }
}

// WithRepoReview makes each new repository wait for a CardOut admin's approval, but an admin's own
// from the board and the static bearer token's; service mode only, like the admin panel.
func WithRepoReview() Option {
	return func(o *options) { o.repoReview = true }
}

// WithLocalOwner sets whether, outside service mode, a loopback request that is not for the public
// host and carries no forwarding header is the owner without signing in; true when not given.
// False leaves such a request what any remote peer gets, and limited by its address.
func WithLocalOwner(trust bool) Option {
	return func(o *options) { o.noLocalOwner = !trust }
}

// WithRateLimits sets the request rate limits.
func WithRateLimits(l ops.RateLimits) Option {
	return func(o *options) { o.limits = l }
}

// WithCounters makes /metrics serve c, the failure counters the caller has handed the GitHub
// clients and the admin alerts it built; without it they are served at 0.
func WithCounters(c *ops.Counters) Option {
	return func(o *options) { o.counters = c }
}

// trustedProxies returns the check for o's trusted proxies, nil outside service mode.
func trustedProxies(o options) func(*http.Request) bool {
	if o.service == nil {
		return nil
	}
	proxies := o.service.TrustedProxies
	return func(r *http.Request) bool { return surface.PeerIn(r, proxies) }
}

// ParsePublicURL validates a --public-url value: an absolute http(s) URL with
// a host and no path, query, fragment or userinfo. The trailing "/" is trimmed.
func ParsePublicURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid public URL %q: %w", raw, err)
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("public URL %q must use http or https", raw)
	case u.Host == "" || u.Hostname() == "":
		return "", fmt.Errorf("public URL %q has no host", raw)
	case u.User != nil:
		return "", fmt.Errorf("public URL %q must not contain userinfo", raw)
	case u.Path != "" && u.Path != "/", u.RawPath != "":
		return "", fmt.Errorf("public URL %q must not have a path", raw)
	case u.RawQuery != "" || u.ForceQuery:
		return "", fmt.Errorf("public URL %q must not have a query", raw)
	case u.Fragment != "" || strings.Contains(raw, "#"):
		return "", fmt.Errorf("public URL %q must not have a fragment", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}
