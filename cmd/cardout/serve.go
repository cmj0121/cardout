// The serve command: its flags and the start-up sequence from the settings to the listening server.

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/web"
)

type ServeCmd struct {
	Listen        string   `default:"127.0.0.1:8080" help:"Address to listen on; must be loopback unless --public-url is set. Stays closed until this process holds the leader lock."`
	StandbyListen string   `name:"standby-listen" placeholder:"ADDR" help:"Address that answers /healthz before the leader lock is held. /readyz is 503 until the lock is held and the database is open. The main --listen port stays closed until then, so a proxy retrying a closed port does not receive a 503 from a process that is not the writer."`
	PublicURL     string   `name:"public-url" help:"Public origin for robots.txt, sitemaps and canonical links (e.g. https://cards.example.com); allows a non-loopback --listen where remote clients (and any request for that host) reach only robots.txt, sitemaps, /w/<slug>/r/<hash> and the /r/<hash> redirect. No TLS built in; a proxy in front must set Host to the public host, should reject other Hosts and must add a forwarding header such as X-Forwarded-For (requests carrying one are limited to the same paths)."`
	Demo          bool     `help:"Seed demo repositories and cards when the database is empty."`
	DataDir       string   `name:"data-dir" default:"cardout-data" help:"Directory for server data such as the git caches of non-GitHub repositories (created 0700)."`
	Mode          string   `enum:"standalone,service" default:"standalone" help:"standalone (loopback, or public mode with --public-url) or service: any peer reaching --public-url gets the board, API and MCP once it carries an OAuth access token or a GitHub session of the account that has CARDOUT_OWNER (an email) verified or of a workspace member, or the optional static bearer CARDOUT_TOKEN (at least 32 bytes) for clients that cannot sign in; both are read from the environment or .env only. Service mode needs --public-url, and GitHub sign-in or CARDOUT_TOKEN."`
	TrustedProxy  []string `name:"trusted-proxy" placeholder:"CIDR" help:"Peer range (e.g. 10.0.0.0/8) whose X-Forwarded-Proto: https is believed; repeatable. Service mode only; without it, the comma-separated CARDOUT_TRUSTED_PROXY environment variable is read in service mode (and ignored otherwise)."`
}

// secretEnv names the master secret; it is read from the environment (or .env) only, never a
// flag, so it does not show in the process list.
const secretEnv = "CARDOUT_SECRET"

// secretPreviousEnv names the secret CARDOUT_SECRET replaced, set while rotating it: the data
// keys and account tokens it sealed are sealed again with the new one at start.
const secretPreviousEnv = "CARDOUT_SECRET_PREVIOUS"

func (c *ServeCmd) Run(logger zerolog.Logger) error {
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer func() {
		// Stop guarantees no more sends, so closing ends watchSignals' goroutine.
		signal.Stop(sigs)
		close(sigs)
	}()
	return c.run(watchSignals(sigs, logger), logger)
}

// run starts the server and serves until lc stops it; a drain begun during startup aborts it.
func (c *ServeCmd) run(lc lifecycle, logger zerolog.Logger) (err error) {
	var opts []server.Option
	service := c.Mode == "service"
	var publicURL string
	if c.PublicURL != "" {
		u, err := server.ParsePublicURL(c.PublicURL)
		if err != nil {
			return err
		}
		publicURL = u
		opts = append(opts, server.WithPublicURL(u))
	}
	switch {
	case service && publicURL == "":
		return errors.New("--mode service needs --public-url")
	case service && !plainOK(publicURL):
		return fmt.Errorf("--mode service needs an https:// --public-url (http:// only on a loopback host such as localhost), got %s", publicURL)
	case !service && len(c.TrustedProxy) > 0:
		return errors.New("--trusted-proxy needs --mode service")
	}
	proxies := c.TrustedProxy
	if service && len(proxies) == 0 {
		proxies = envList(trustedProxyEnv)
	}
	box, err := secret.New(os.Getenv(secretEnv), os.Getenv(secretPreviousEnv))
	if err != nil {
		return err
	}
	for _, k := range []string{secretEnv, secretPreviousEnv} {
		if err := os.Unsetenv(k); err != nil {
			return err
		}
	}
	var servicePublic string
	if service {
		servicePublic = publicURL
	}
	authCfg, err := authConfig(logger, c.Listen, box != nil, servicePublic)
	if err != nil {
		return err
	}
	svc, err := serviceConfig(service, proxies, authCfg != nil)
	if err != nil {
		return err
	}
	alertCfg, err := alertConfig(logger, service, publicURL)
	if err != nil {
		return err
	}
	counters := ops.NewCounters()
	opts = append(opts, server.WithCounters(counters))
	review, err := repoReview(logger, service)
	if err != nil {
		return err
	}
	local, err := localOwner(logger, service, publicURL)
	if err != nil {
		return err
	}
	opts = append(opts, server.WithLocalOwner(local))
	mustSession, err := requireSession(service, authCfg != nil)
	if err != nil {
		return err
	}
	if svc != nil && authCfg != nil && strings.HasPrefix(publicURL, "https://") && len(svc.TrustedProxies) == 0 {
		return errors.New("GitHub sign-in on an https:// --public-url needs --trusted-proxy (or " + trustedProxyEnv +
			"): cardout serves no TLS, so the TLS proxy in front must be trusted for Secure cookies and the sign-in origin")
	}
	perUser, err := workspacesPerUser(service)
	if err != nil {
		return err
	}
	logRegistration(logger, perUser, review)
	limits, err := rateLimits()
	if err != nil {
		return err
	}
	share, err := workerShare()
	if err != nil {
		return err
	}
	api, err := githubAPIBase()
	if err != nil {
		return err
	}
	signIn, err := githubOAuthEndpoint()
	if err != nil {
		return err
	}
	ghAPI := gitsrc.NewGitHubAPI(nil, api, logger, countGitHub(counters))
	opts = append(opts, server.WithWorkspaces(perUser), server.WithWorkerShare(share),
		server.WithGitHubAPI(ghAPI), server.WithRateLimits(limits))
	app, err := githubAppConfig(logger)
	if err != nil {
		return err
	}
	if app != nil {
		ghApp := gitsrc.NewApp(nil, api, app.id, app.key, logger, countGitHub(counters))
		opts = append(opts, server.WithGitHubApp(ghApp, app.webhookSecret))
		if authCfg != nil {
			verified, err := checkAppClientID(ghApp, app.id, authCfg.ClientID, logger)
			if err != nil {
				return err
			}
			if verified {
				opts = append(opts, server.WithAppClientVerified())
			}
		}
		ev := logger.Info()
		if authCfg == nil {
			ev = logger.Warn()
		}
		ev.Int64("app_id", app.id).Bool("sign_in", authCfg != nil).
			Msg("GitHub App enabled; workspaces link an installation from the board, which needs GitHub sign-in")
	}
	scope, err := githubScope()
	if err != nil {
		return err
	}
	if authCfg != nil {
		authCfg.Endpoint, authCfg.RepoScope = signIn, scope
		opts = append(opts, server.WithAuth(*authCfg))
		logger.Info().Str("callback", authCfg.CallbackURL).Str("scope", scope).Bool("require_session", mustSession).Msg("GitHub sign-in enabled")
	}
	if review {
		opts = append(opts, server.WithRepoReview())
		logger.Info().Msg("repository review on: a new repository waits for a CardOut admin")
		if authCfg == nil {
			logger.Warn().Msg("repository review is on, but GitHub sign-in is off: no CardOut admin can sign in to approve a repository; set " +
				githubClientIDEnv + " and " + githubClientSecretEnv)
		}
	}
	if mustSession {
		opts = append(opts, server.WithRequireSession())
	}
	if svc != nil {
		opts = append(opts, server.WithService(*svc))
		callback := "none (GitHub sign-in off; the board cannot sign in)"
		if authCfg != nil {
			callback = authCfg.CallbackURL
		}
		logger.Info().Str("mode", c.Mode).Str("public_url", publicURL).Str("callback", callback).
			Str("owner", svc.Owner).Strs("trusted_proxies", proxies).Msg("service mode configured")
	}
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return err
	}
	private, err := gitPrivate()
	if err != nil {
		return err
	}
	opts = append(opts, server.WithReader(gitsrc.New(c.DataDir, nil, api, private, logger, countGitHub(counters))))
	ctx := lc.drain
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	var standby *standbyServer
	if c.StandbyListen != "" {
		standby, err = listenStandby(c.StandbyListen, lc.flag, logger)
		if err != nil {
			return err
		}
		defer standby.shutdown()
	}
	if err := checkRLS(ctx, cfg, service, rlsProbe, logger); err != nil {
		return err
	}
	var alerts *adminalert.Notifier
	if alertCfg != nil {
		// Drained last, once the store is closed and the leader lock released, so the next leader
		// need not wait for it; nothing queues an alert by then, as the server and the store's
		// read-only hook have stopped.
		alerts = adminalert.New(*alertCfg, logger, countAlerts(counters))
		defer drainAlerts(alerts)
	}
	logger.Info().Str("driver", cfg.Driver).Msg("waiting for the leader lock")
	release, lost, err := sqlstore.AcquireLeader(ctx, cfg)
	if err != nil {
		return err
	}
	// Close the database before the lock goes, so the next process cannot open it early.
	defer release()
	logger.Info().Msg("leader lock held")
	lc, leaderErr := followLeader(lc, lost, logger)
	defer func() { err = errors.Join(err, leaderErr()) }()
	ctx = lc.drain
	dbOpts := []sqlstore.Option{sqlstore.WithLeaderFence()}
	if alerts != nil {
		opts = append(opts, server.WithAlerts(alerts))
		dbOpts = append(dbOpts, sqlstore.WithReadOnlyHook(func(slug string) {
			alerts.Send(adminalert.Event{Kind: adminalert.WorkspaceReadOnly, Items: []string{slug}})
		}))
		logger.Info().Strs("channels", alerts.Channels()).Msg("admin alerts on")
	}
	st, err := openDB(ctx, cfg, box, logger, dbOpts...)
	if err != nil {
		return err
	}
	defer closeInto(&err, st)
	if err := upgradeKeys(ctx, st, logger); err != nil {
		return err
	}
	if err := upgradeWarnings(ctx, st, logger, box != nil); err != nil {
		return err
	}
	admins := auth.NewAdmins(envList(adminsEnv), st, ghAPI, logger)
	if err := admins.Pin(ctx); err != nil {
		return err
	}
	opts = append(opts, server.WithAdmins(admins))
	if c.Demo {
		seeded, err := st.SeedDemo(ctx)
		if err != nil {
			return err
		}
		if seeded {
			logger.Info().Msg("demo data seeded")
		} else {
			logger.Info().Msg("demo skipped: database is not empty")
		}
	}
	if standby != nil {
		standby.markReady()
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("startup interrupted: %w", err)
	}
	return serve(lc, c.Listen, st, logger, opts...)
}

// serve runs the server with the scheduled merge check until lc stops it or the server
// fails. The drain stops the merge check; either way it has returned before serve does.
func serve(lc lifecycle, listen string, st store.Store, logger zerolog.Logger, opts ...server.Option) error {
	loop, cancel := context.WithCancel(lc.drain)
	var checks sync.WaitGroup
	defer func() {
		cancel()
		checks.Wait()
	}()
	h := server.New(logger, web.Assets(), st, append(opts, server.WithDrain(lc.flag), server.WithMergeCheck(loop, &checks))...)
	return server.Run(lc.stop, listen, h, logger, opts...)
}
