package main

import (
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/joho/godotenv"
	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/app/fairpool"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/safego"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/version"
	"github.com/cmj0121/cardout/web"
)

type CLI struct {
	Version  kong.VersionFlag `help:"Print version information and exit."`
	Verbose  int              `short:"v" type:"counter" help:"Increase log verbosity (-v for debug)."`
	Serve    ServeCmd         `cmd:"" help:"Run the CardOut web server (loopback only unless --public-url is set). The master secret that encrypts stored GitHub tokens (at least 32 bytes, e.g. openssl rand -hex 32) is read from the CARDOUT_SECRET environment variable or .env only; without it no token can be stored. The database is chosen by CARDOUT_DB_DRIVER (sqlite, the default, or postgres) and CARDOUT_DB_DSN (the SQLite file, default cardout.db; required for postgres, e.g. postgres://user:pass@host:5432/cardout), read from the environment or .env only. serve waits for the leader lock before it opens the database, so two processes never write one database."`
	Export   ExportCmd        `cmd:"" help:"Write the whole board to one JSON file. Tokens, sessions and other secrets are omitted. Export does not take the leader lock, so it can run while serve is up."`
	Import   ImportCmd        `cmd:"" help:"Read a board JSON file into the database. Refuses when a repository hash or URL is already there, unless --on-conflict=replace. Import takes the leader lock without waiting, so stop serve first."`
	Backup   BackupCmd        `cmd:"" help:"Copy the whole SQLite database, tokens, sessions and keys included, with VACUUM INTO. Backup does not take the leader lock, so it can run while serve is up. Back up PostgreSQL with pg_dump instead."`
	Restore  RestoreCmd       `cmd:"" help:"Replace the SQLite database with a backup, keeping the replaced one beside it as <db>.pre-restore-<time>. Restore takes the leader lock without waiting, so stop serve first. Restore PostgreSQL with pg_restore instead."`
	Snapshot SnapshotCmd      `cmd:"" help:"Write a timestamped backup of the SQLite database to --dir and keep the newest --keep; make up runs it before a new version migrates. Without a database it does nothing."`
	Migrate  MigrateCmd       `cmd:"" help:"Manage the database schema; serve migrates it up on start. The database is chosen as for serve (CARDOUT_DB_DRIVER and CARDOUT_DB_DSN)."`
	Clone    CloneCmd         `cmd:"" help:"Clone a repository on the board by its hash, or record an existing clone with --map, in ~/.config/cardout/repos.yaml, where agents find each repository's clone. The clone's origin must be the repository's URL."`
}

type MigrateCmd struct {
	DownTo  MigrateDownToCmd  `cmd:"" name:"down-to" help:"Roll the schema back to <version>, to run an older cardout binary (stop the server first)."`
	Version MigrateVersionCmd `cmd:"" help:"Print the schema version the database is at (0 without one), without migrating it; safe while serve runs."`
}

type MigrateVersionCmd struct{}

func (c *MigrateVersionCmd) Run(zerolog.Logger) error {
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	v, err := sqlstore.SchemaVersionOf(context.Background(), cfg)
	if err != nil {
		return err
	}
	_, err = fmt.Println(v)
	return err
}

type MigrateDownToCmd struct {
	Version int64 `arg:"" help:"Schema version to roll back to (e.g. 5)."`
}

func (c *MigrateDownToCmd) Run(logger zerolog.Logger) error {
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	release, err := sqlstore.TryLeader(context.Background(), cfg)
	if err != nil {
		if core.CodeOf(err) == core.Busy {
			return errors.New("the server holds the database lock; stop it before migrate down-to")
		}
		return err
	}
	defer release()
	v, err := sqlstore.MigrateDownTo(context.Background(), cfg, c.Version)
	if err != nil {
		return err
	}
	logger.Info().Str("driver", cfg.Driver).Int64("schema", v).Msg("database migrated down")
	return nil
}

type ServeCmd struct {
	Listen        string   `default:"127.0.0.1:8080" help:"Address to listen on; must be loopback unless --public-url is set. Stays closed until this process holds the leader lock."`
	StandbyListen string   `name:"standby-listen" placeholder:"ADDR" help:"Address that answers /healthz before the leader lock is held. /readyz is 503 until the lock is held and the database is open. The main --listen port stays closed until then, so a proxy retrying a closed port does not receive a 503 from a process that is not the writer."`
	PublicURL     string   `name:"public-url" help:"Public origin for robots.txt, sitemaps and canonical links (e.g. https://cards.example.com); allows a non-loopback --listen where remote clients (and any request for that host) reach only robots.txt, sitemaps, /w/<slug>/r/<hash> and the /r/<hash> redirect. No TLS built in; a proxy in front must set Host to the public host, should reject other Hosts and must add a forwarding header such as X-Forwarded-For (requests carrying one are limited to the same paths)."`
	Demo          bool     `help:"Seed demo repositories and cards when the database is empty."`
	DataDir       string   `name:"data-dir" default:"cardout-data" help:"Directory for server data such as the git caches of non-GitHub repositories (created 0700)."`
	Mode          string   `enum:"standalone,service" default:"standalone" help:"standalone (loopback, or public mode with --public-url) or service: any peer reaching --public-url gets the board, API and MCP once it carries an OAuth access token or a GitHub session of the account that has CARDOUT_OWNER (an email) verified or of a workspace member, or the optional static bearer CARDOUT_TOKEN (at least 32 bytes) for clients that cannot sign in; both are read from the environment or .env only. Service mode needs --public-url, and GitHub sign-in or CARDOUT_TOKEN."`
	TrustedProxy  []string `name:"trusted-proxy" placeholder:"CIDR" help:"Peer range (e.g. 10.0.0.0/8) whose X-Forwarded-Proto: https is believed; repeatable. Service mode only; without it, the comma-separated CARDOUT_TRUSTED_PROXY environment variable is read in service mode (and ignored otherwise)."`
}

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
	if svc != nil && authCfg != nil && strings.HasPrefix(publicURL, "https://") && len(svc.TrustedProxies) == 0 {
		return errors.New("GitHub sign-in on an https:// --public-url needs --trusted-proxy (or " + trustedProxyEnv +
			"): cardout serves no TLS, so the TLS proxy in front must be trusted for Secure cookies and the sign-in origin")
	}
	perUser, err := workspacesPerUser()
	if err != nil {
		return err
	}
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
	opts = append(opts, server.WithWorkspaces(perUser), server.WithWorkerShare(share),
		server.WithGitHubAPI(gitsrc.NewGitHubAPI(nil, api, logger)),
		server.WithAdmins(envList(adminsEnv)), server.WithRateLimits(limits))
	app, err := githubAppConfig(logger)
	if err != nil {
		return err
	}
	if app != nil {
		ghApp := gitsrc.NewApp(nil, api, app.id, app.key, logger)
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
	if authCfg != nil {
		authCfg.Endpoint = signIn
		opts = append(opts, server.WithAuth(*authCfg))
		logger.Info().Str("callback", authCfg.CallbackURL).Msg("GitHub sign-in enabled")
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
	opts = append(opts, server.WithReader(gitsrc.New(c.DataDir, nil, api, logger)))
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
	st, err := openDB(ctx, cfg, box, logger, sqlstore.WithLeaderFence())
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

// drainTimeout is how long a graceful stop drains before the server shuts down.
var drainTimeout = 5 * time.Second

// lifecycle sequences a graceful stop: drain is done on the first signal, once flag has
// started; stop is done drainTimeout later or on a second signal, whichever comes first.
type lifecycle struct {
	flag  *reqctx.Drain
	drain context.Context
	stop  context.Context
}

// watchSignals drives a lifecycle from sigs until sigs is closed; signals after stop
// are only logged, so a third one never blocks or cuts the shutdown short.
func watchSignals(sigs <-chan os.Signal, logger zerolog.Logger) lifecycle {
	drain, startDrain := context.WithCancel(context.Background())
	stop, stopNow := context.WithCancel(context.Background())
	lc := lifecycle{flag: &reqctx.Drain{}, drain: drain, stop: stop}
	safego.Go(logger, "signal watch", func() {
		defer stopNow()
		sig, ok := <-sigs
		if !ok {
			return
		}
		lc.flag.Start()
		startDrain()
		logger.Info().Str("signal", sig.String()).Dur("timeout", drainTimeout).
			Msg("draining: /readyz reports 503, new streams are refused, the merge check has stopped (first reads of repositories imported now are dropped)")
		timer := time.NewTimer(drainTimeout)
		select {
		case <-timer.C:
		case sig, ok := <-sigs:
			timer.Stop()
			if !ok {
				return
			}
			logger.Info().Str("signal", sig.String()).Msg("second signal: skipping the rest of the drain")
		}
		stopNow()
		for sig := range sigs {
			logger.Info().Str("signal", sig.String()).Msg("already shutting down")
		}
	})
	return lc
}

// followLeader returns lc ended at once, without a drain, when lost fires: a process that
// is no longer the leader must stop serving and writing. done stops the watch and returns
// the loss, if any, so serve exits non-zero and the supervisor restarts it.
func followLeader(lc lifecycle, lost <-chan error, logger zerolog.Logger) (_ lifecycle, done func() error) {
	drain, endDrain := context.WithCancel(lc.drain)
	stop, endStop := context.WithCancel(lc.stop)
	quit, watched := make(chan struct{}), make(chan struct{})
	var lostErr error
	safego.Go(logger, "leader watch", func() {
		defer close(watched)
		select {
		case lostErr = <-lost:
			if p, ok := errors.AsType[*safego.PanicError](lostErr); ok {
				safego.Log(logger, p)
			}
			logger.Error().Err(lostErr).Msg("leader lock lost: stopping without a drain")
			lc.flag.Start()
			endDrain()
			endStop()
		case <-quit:
		}
	})
	return lifecycle{flag: lc.flag, drain: drain, stop: stop}, func() error {
		close(quit)
		<-watched
		endDrain()
		endStop()
		return lostErr
	}
}

// secretEnv names the master secret; it is read from the environment (or .env) only, never a
// flag, so it does not show in the process list.
const secretEnv = "CARDOUT_SECRET"

// secretPreviousEnv names the secret CARDOUT_SECRET replaced, set while rotating it: the data
// keys and account tokens it sealed are sealed again with the new one at start.
const secretPreviousEnv = "CARDOUT_SECRET_PREVIOUS"

// GitHub sign-in settings; like the secret they are environment-only.
const (
	githubClientIDEnv     = "CARDOUT_GITHUB_CLIENT_ID"
	githubClientSecretEnv = "CARDOUT_GITHUB_CLIENT_SECRET"
	githubCallbackEnv     = "CARDOUT_GITHUB_CALLBACK_URL"
	callbackPath          = "/auth/github/callback"
)

// authConfig reads the GitHub sign-in settings and removes the client secret from the
// environment; nil when sign-in is not configured. In service mode (servicePublic is the
// public origin) the callback is on the public host; otherwise it must reach this server
// on listen's port through a loopback host, as the Host guard accepts, and a non-loopback
// listen (e.g. a container's 0.0.0.0) leaves sign-in off with a warning.
func authConfig(logger zerolog.Logger, listen string, hasSecret bool, servicePublic string) (*auth.Config, error) {
	id, sec := os.Getenv(githubClientIDEnv), os.Getenv(githubClientSecretEnv)
	if err := os.Unsetenv(githubClientSecretEnv); err != nil {
		return nil, err
	}
	switch {
	case id == "" && sec == "":
		return nil, nil
	case id == "" || sec == "":
		return nil, errors.New(githubClientIDEnv + " and " + githubClientSecretEnv + " must be set together")
	case !hasSecret:
		return nil, errors.New("GitHub sign-in needs " + secretEnv)
	}
	if servicePublic != "" {
		return serviceCallback(id, sec, servicePublic)
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, fmt.Errorf("invalid listen address %q: %w", listen, err)
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		logger.Warn().Str("listen", listen).
			Msg("GitHub sign-in skipped: " + githubClientIDEnv + " is set but --listen is not loopback; sign-in outside service mode is local-only")
		return nil, nil
	}
	if port == "0" {
		return nil, errors.New("GitHub sign-in needs a fixed --listen port")
	}
	callback := os.Getenv(githubCallbackEnv)
	if callback == "" {
		cbHost := "127.0.0.1"
		if ip != nil {
			cbHost = ip.String()
		}
		hostPort := net.JoinHostPort(cbHost, port)
		if port == "80" {
			hostPort = strings.TrimSuffix(hostPort, ":80")
		}
		return &auth.Config{ClientID: id, ClientSecret: sec, CallbackURL: "http://" + hostPort + callbackPath}, nil
	}
	u, err := url.Parse(callback)
	if err != nil || u.Scheme != "http" || u.Path != callbackPath || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%s must be an http:// URL with path %s (cardout serves no TLS)", githubCallbackEnv, callbackPath)
	}
	cbPort := u.Port()
	if cbPort == "" {
		cbPort = "80"
	}
	h := strings.ToLower(u.Hostname())
	loopback := h == "localhost" || h == "127.0.0.1" || h == "::1" || (ip != nil && net.ParseIP(h).Equal(ip))
	if !loopback || cbPort != port {
		return nil, fmt.Errorf("%s must be on a loopback host at the --listen port %s (sign-in is local-only)", githubCallbackEnv, port)
	}
	return &auth.Config{ClientID: id, ClientSecret: sec, CallbackURL: callback}, nil
}

// serviceCallback is the service-mode AuthConfig: the callback defaults to the public origin's,
// and an override must be on the public host, over https (http only on a loopback host).
func serviceCallback(id, sec, public string) (*auth.Config, error) {
	callback := os.Getenv(githubCallbackEnv)
	if callback == "" {
		return &auth.Config{ClientID: id, ClientSecret: sec, CallbackURL: public + callbackPath}, nil
	}
	u, err := url.Parse(callback)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Path != callbackPath || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%s must be an http(s):// URL with path %s", githubCallbackEnv, callbackPath)
	}
	pu, err := url.Parse(public)
	if err != nil {
		return nil, err
	}
	if hostPort(u) != hostPort(pu) {
		return nil, fmt.Errorf("%s must be on the public host %s", githubCallbackEnv, pu.Host)
	}
	if !plainOK(callback) {
		return nil, fmt.Errorf("%s must be https:// (http:// only on a loopback host such as localhost)", githubCallbackEnv)
	}
	return &auth.Config{ClientID: id, ClientSecret: sec, CallbackURL: callback}, nil
}

// plainOK reports whether raw is https, or http on a loopback host (localhost, 127.0.0.1, [::1]).
func plainOK(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	h := strings.ToLower(u.Hostname())
	ip := net.ParseIP(h)
	return u.Scheme == "http" && (h == "localhost" || ip != nil && ip.IsLoopback())
}

// hostPort is u's lower-cased host with the scheme's default port filled in.
func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// GitHub App settings; like the secret they are environment-only, and the three go together.
const (
	githubAppIDEnv         = "CARDOUT_GITHUB_APP_ID"
	githubAppKeyEnv        = "CARDOUT_GITHUB_APP_KEY"
	githubAppKeyFileEnv    = "CARDOUT_GITHUB_APP_KEY_FILE"
	githubWebhookSecretEnv = "CARDOUT_GITHUB_WEBHOOK_SECRET"
)

type githubApp struct {
	id            int64
	key           *rsa.PrivateKey
	webhookSecret string
}

// githubAppConfig reads the GitHub App settings and removes the key and the webhook secret
// from the environment; nil when none is set, and an error naming the missing ones when only
// some are. The key is the App's PEM private key; a literal \n in it reads as a newline. It may
// instead come from the file CARDOUT_GITHUB_APP_KEY_FILE names, such as a mounted .pem; the two
// together stop the server, and a file that its group or others may read logs a warning.
func githubAppConfig(logger zerolog.Logger) (*githubApp, error) {
	id, key, secret := os.Getenv(githubAppIDEnv), os.Getenv(githubAppKeyEnv), os.Getenv(githubWebhookSecretEnv)
	keyFile := strings.TrimSpace(os.Getenv(githubAppKeyFileEnv))
	for _, name := range []string{githubAppKeyEnv, githubAppKeyFileEnv, githubWebhookSecretEnv} {
		if err := os.Unsetenv(name); err != nil {
			return nil, err
		}
	}
	if keyFile != "" {
		if strings.TrimSpace(key) != "" {
			return nil, fmt.Errorf("set %s or %s, not both", githubAppKeyEnv, githubAppKeyFileEnv)
		}
		b, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", githubAppKeyFileEnv, err)
		}
		key = string(b)
		if info, err := os.Stat(keyFile); err == nil && info.Mode().Perm()&0o077 != 0 {
			logger.Warn().Str("file", keyFile).Str("mode", info.Mode().Perm().String()).
				Msg(githubAppKeyFileEnv + " is readable by its group or others; chmod 600 it")
		}
	}
	var missing []string
	for name, v := range map[string]string{githubAppIDEnv: id, githubAppKeyEnv: key, githubWebhookSecretEnv: secret} {
		if strings.TrimSpace(v) == "" {
			missing = append(missing, name)
		}
	}
	switch len(missing) {
	case 3:
		return nil, nil
	case 0:
	default:
		slices.Sort(missing)
		return nil, fmt.Errorf("the GitHub App needs %s, %s and %s together; missing %s",
			githubAppIDEnv, githubAppKeyEnv, githubWebhookSecretEnv, strings.Join(missing, ", "))
	}
	n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
	if err != nil || n <= 0 {
		return nil, fmt.Errorf("%s=%q is not a GitHub App id (a positive whole number)", githubAppIDEnv, id)
	}
	pk, err := gitsrc.ParseAppKey([]byte(strings.ReplaceAll(key, `\n`, "\n")))
	if err != nil {
		if keyFile != "" {
			return nil, fmt.Errorf("%s: %s is not a PEM RSA private key", githubAppKeyFileEnv, keyFile)
		}
		return nil, errors.New(githubAppKeyEnv + " is not a PEM RSA private key")
	}
	return &githubApp{id: n, key: pk, webhookSecret: secret}, nil
}

// Service-mode credentials; like the secret they are environment-only.
const (
	tokenEnv    = "CARDOUT_TOKEN"
	ownerEnv    = "CARDOUT_OWNER"
	minTokenLen = 32
	// trustedProxyEnv stands in for --trusted-proxy in service mode, so compose can pass it
	// without breaking standalone runs that leave it set.
	trustedProxyEnv = "CARDOUT_TRUSTED_PROXY"
)

// Workspace settings, read from the environment or .env.
const (
	workspacesEnv  = "CARDOUT_WORKSPACES_PER_USER"
	gitHostsEnv    = "CARDOUT_GIT_HOSTS"
	adminsEnv      = "CARDOUT_ADMINS"
	workerShareEnv = "CARDOUT_WORKER_SHARE"
	graceDaysEnv   = "CARDOUT_GRACE_DAYS"
)

// Request rate limits per minute, read from the environment or .env; 0 turns one off.
const (
	rateTokenEnv     = "CARDOUT_RATE_LIMIT_TOKEN"
	rateWorkspaceEnv = "CARDOUT_RATE_LIMIT_WORKSPACE"
	rateIPEnv        = "CARDOUT_RATE_LIMIT_IP"
)

// rateLimits reads the request rate limits, each ops.DefaultRateLimits' when unset.
func rateLimits() (ops.RateLimits, error) {
	l := ops.DefaultRateLimits
	for _, f := range []struct {
		env string
		dst *int
	}{{rateTokenEnv, &l.Token}, {rateWorkspaceEnv, &l.Workspace}, {rateIPEnv, &l.IP}} {
		v := strings.TrimSpace(os.Getenv(f.env))
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return l, fmt.Errorf("%s=%q is not a whole number of 0 or more", f.env, v)
		}
		*f.dst = n
	}
	return l, nil
}

// githubAPIEnv names the GitHub REST API base every GitHub call goes to, for a fake GitHub in
// tests or a GitHub Enterprise Server; GitHub sign-in's pages follow CARDOUT_GITHUB_URL instead.
const githubAPIEnv = "CARDOUT_GITHUB_API_URL"

// appClientIDDoc is the docs section on GitHub sign-in with the GitHub App's own client ID.
const appClientIDDoc = "docs/modes.md#sign-in-with-the-apps-client-id"

// nonSuperuserRoleDoc is the docs section with the steps to give CardOut a PostgreSQL role
// that is no superuser and has no BYPASSRLS; productionChecklistDoc is the checklist naming it.
const (
	nonSuperuserRoleDoc    = "docs/modes.md#a-non-superuser-role"
	productionChecklistDoc = "docs/modes.md#production-checklist"
)

// rlsBypassWarning is logged at start when the database role skips row-level security.
const rlsBypassWarning = "the database role is a superuser or has BYPASSRLS, so PostgreSQL skips the row-level " +
	"security between workspaces; connect as a role without them, created as " + nonSuperuserRoleDoc +
	" shows (item 3 of " + productionChecklistDoc + ")"

// appClientTimeout bounds the start-up check of the GitHub App's client ID.
var appClientTimeout = 10 * time.Second

// checkAppClientID checks that GitHub sign-in's clientID is the GitHub App's own: an error,
// which stops the server, when it is another; true when it is; false with a warning when
// GitHub could not be asked, and the board asks again later.
func checkAppClientID(app repocreds.GitHubApp, appID int64, clientID string, logger zerolog.Logger) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), appClientTimeout)
	defer cancel()
	err := repocreds.CheckAppClientID(ctx, app, clientID)
	var mm *repocreds.ClientIDMismatch
	switch {
	case err == nil:
		logger.Info().Int64("app_id", appID).Msg("GitHub sign-in uses the GitHub App's client ID")
		return true, nil
	case errors.As(err, &mm):
		appPrefix, signIn := repocreds.ClientIDPrefixes(mm.App, mm.SignIn)
		return false, fmt.Errorf("%s=%s is not the client ID %s of the GitHub App %s=%d, so no workspace can link an installation: "+
			"set %s and %s to that App's own client ID and a client secret generated on its settings page; see %s",
			githubClientIDEnv, signIn, appPrefix, githubAppIDEnv, appID, githubClientIDEnv, githubClientSecretEnv, appClientIDDoc)
	default:
		logger.Warn().Err(err).Int64("app_id", appID).
			Msg("could not check that GitHub sign-in uses the GitHub App's client ID; the board checks again when it shows the GitHub App")
		return false, nil
	}
}

// githubAPIBase reads the GitHub REST API base: https://api.github.com when unset.
func githubAPIBase() (string, error) {
	base, err := gitsrc.ParseAPIBase(strings.TrimSpace(os.Getenv(githubAPIEnv)))
	if err != nil {
		return "", fmt.Errorf("%s: %w", githubAPIEnv, err)
	}
	return base, nil
}

// githubWebEnv names the GitHub web base GitHub sign-in sends people to and exchanges its code
// at, for a GitHub Enterprise Server or a fake GitHub in tests, next to CARDOUT_GITHUB_API_URL.
const githubWebEnv = "CARDOUT_GITHUB_URL"

// githubOAuthEndpoint reads GitHub sign-in's OAuth endpoint from CARDOUT_GITHUB_URL: the zero
// Endpoint, which is github.com's, when unset.
func githubOAuthEndpoint() (oauth2.Endpoint, error) {
	v := strings.TrimSpace(os.Getenv(githubWebEnv))
	if v == "" {
		return oauth2.Endpoint{}, nil
	}
	base, err := gitsrc.ParseAPIBase(v)
	if err != nil {
		return oauth2.Endpoint{}, fmt.Errorf("%s: %w", githubWebEnv, err)
	}
	return oauth2.Endpoint{AuthURL: base + "/login/oauth/authorize", TokenURL: base + "/login/oauth/access_token"}, nil
}

// workspacesPerUser reads how many workspaces one login may own: server.DefaultWorkspacesPerUser
// when unset, 0 to turn creating them off.
func workspacesPerUser() (int, error) {
	v := strings.TrimSpace(os.Getenv(workspacesEnv))
	if v == "" {
		return server.DefaultWorkspacesPerUser, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s=%q is not a whole number of 0 or more", workspacesEnv, v)
	}
	return n, nil
}

// workerShare reads how many merge checks, and how many issue syncs, one workspace runs at a
// time: fairpool.DefaultShare when unset, else a whole number of 1 or more.
func workerShare() (int, error) {
	v := strings.TrimSpace(os.Getenv(workerShareEnv))
	if v == "" {
		return fairpool.DefaultShare, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s=%q is not a whole number of 1 or more", workerShareEnv, v)
	}
	return n, nil
}

// graceDays reads how many days a workspace over its plan stays writable:
// core.DefaultGraceDays when unset, 0 to turn it read only at once.
func graceDays() (int, error) {
	v := strings.TrimSpace(os.Getenv(graceDaysEnv))
	if v == "" {
		return core.DefaultGraceDays, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s=%q is not a whole number of 0 or more", graceDaysEnv, v)
	}
	return n, nil
}

// envList splits a comma-separated environment variable, dropping blanks.
func envList(name string) []string {
	var out []string
	for _, v := range strings.Split(os.Getenv(name), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// serviceConfig reads the service-mode credentials and removes the token from the environment;
// nil outside service mode. signIn tells whether GitHub sign-in is on, which needs the owner.
func serviceConfig(service bool, proxies []string, signIn bool) (*auth.ServiceConfig, error) {
	token, owner := os.Getenv(tokenEnv), os.Getenv(ownerEnv)
	if err := os.Unsetenv(tokenEnv); err != nil {
		return nil, err
	}
	if !service {
		return nil, nil
	}
	switch {
	case token == "" && !signIn:
		return nil, errors.New("--mode service needs GitHub sign-in (clients then sign in with OAuth) or " + tokenEnv + " (e.g. openssl rand -hex 32)")
	case token != "" && len(token) < minTokenLen:
		return nil, fmt.Errorf("%s must be at least %d bytes (e.g. openssl rand -hex 32)", tokenEnv, minTokenLen)
	case signIn && owner == "":
		return nil, errors.New("GitHub sign-in in service mode needs " + ownerEnv + " (the owner's email, verified on their GitHub account)")
	case signIn && !isEmail(owner):
		return nil, fmt.Errorf("%s must be the owner's email address (verified on their GitHub account), not a GitHub login", ownerEnv)
	}
	cfg := &auth.ServiceConfig{Token: token, Owner: owner}
	for _, p := range proxies {
		prefix, err := netip.ParsePrefix(p)
		if err != nil {
			return nil, fmt.Errorf("--trusted-proxy %q is not a CIDR (e.g. 10.0.0.0/8)", p)
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, prefix.Masked())
	}
	return cfg, nil
}

// isEmail reports whether s is a bare email address (local@domain, no display name).
func isEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Name == "" && a.Address == s
}

// dbDriverEnv and dbDSNEnv choose the database; like the secret they are environment-only, so
// a DSN password does not show in the process list.
const (
	dbDriverEnv = "CARDOUT_DB_DRIVER"
	dbDSNEnv    = "CARDOUT_DB_DSN"
)

// dbConfig reads the database settings from the environment and removes the DSN from it.
func dbConfig() (sqlstore.Config, error) {
	cfg := sqlstore.Config{Driver: os.Getenv(dbDriverEnv), DSN: os.Getenv(dbDSNEnv)}
	if err := os.Unsetenv(dbDSNEnv); err != nil {
		return sqlstore.Config{}, err
	}
	switch cfg.Driver {
	case "", "sqlite":
		cfg.Driver = "sqlite"
		if cfg.DSN == "" {
			cfg.DSN = "cardout.db"
		}
	case "postgres":
		if cfg.DSN == "" {
			return sqlstore.Config{}, errors.New(dbDSNEnv + " is required when " + dbDriverEnv + "=postgres")
		}
		if _, err := pgconn.ParseConfig(cfg.DSN); err != nil {
			return sqlstore.Config{}, errors.New(dbDSNEnv + " is not a valid PostgreSQL DSN") // pgx's error may quote the password
		}
	default:
		return sqlstore.Config{}, fmt.Errorf("%s=%q is not supported; use sqlite or postgres", dbDriverEnv, cfg.Driver)
	}
	return cfg, nil
}

// openDB opens the database cfg names, migrating it unless opts hold sqlstore.WithoutMigrate, and logs
// where it is, with any password redacted.
func openDB(ctx context.Context, cfg sqlstore.Config, box *secret.Box, logger zerolog.Logger, opts ...sqlstore.Option) (*sqlstore.SQL, error) {
	where := redactDSN(cfg.DSN)
	if cfg.Driver == "sqlite" {
		abs, err := filepath.Abs(cfg.DSN)
		if err != nil {
			return nil, err
		}
		where = abs
	}
	grace, err := graceDays()
	if err != nil {
		return nil, err
	}
	opts = append([]sqlstore.Option{sqlstore.WithSecret(box), sqlstore.WithGitHosts(envList(gitHostsEnv)), sqlstore.WithGraceDays(grace), sqlstore.WithLogger(logger)}, opts...)
	st, err := sqlstore.Open(ctx, cfg, opts...)
	if err != nil {
		return nil, fmt.Errorf("open %s database %s: %w", cfg.Driver, where, err)
	}
	schema, err := st.SchemaVersion(ctx)
	if err != nil {
		return nil, errors.Join(err, st.Close())
	}
	logger.Info().Str("driver", cfg.Driver).Str("db", where).Int64("schema", schema).Bool("tokens", box != nil).Msg("database ready")
	if cfg.Driver == "postgres" {
		on, err := st.RowSecurity(ctx)
		if err != nil {
			return nil, errors.Join(err, st.Close())
		}
		if !on {
			logger.Warn().Msg(rlsBypassWarning)
		}
	}
	return st, nil
}

// redactDSN renders a PostgreSQL DSN (URL or keyword/value) as a URL with the password replaced
// by xxxxx; a DSN that does not parse is not shown at all.
func redactDSN(dsn string) string {
	c, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return "(unparseable DSN)"
	}
	user := c.User
	if c.Password != "" {
		user += ":xxxxx"
	}
	return fmt.Sprintf("postgres://%s@%s/%s", user, net.JoinHostPort(c.Host, fmt.Sprint(c.Port)), c.Database)
}

// upgradeKeys brings the stored keys and tokens up to the current secret and logs how many it
// changed, never a key or a token.
func upgradeKeys(ctx context.Context, st *sqlstore.SQL, logger zerolog.Logger) error {
	up, err := st.UpgradeKeys(ctx)
	if err != nil {
		return fmt.Errorf("upgrade data keys: %w", err)
	}
	if up.Created+up.Rewrapped+up.Resealed > 0 {
		logger.Info().Int("created", up.Created).Int("rewrapped", up.Rewrapped).Int("resealed", up.Resealed).Msg("data keys upgraded")
	}
	if up.Unreadable > 0 {
		logger.Warn().Int("unreadable", up.Unreadable).
			Msg("some stored keys or tokens open with neither " + secretEnv + " nor " + secretPreviousEnv + "; they stay unreadable until the secret they were stored with is set")
	}
	return nil
}

// upgradeWarnings logs what an upgrade left for the operator: legacy repositories (no URL)
// with open cards, which the server-side merge check cannot read, and stored tokens that
// cannot be decrypted because no secret is set.
func upgradeWarnings(ctx context.Context, st interface {
	store.Repos
	store.Merges
}, logger zerolog.Logger, hasSecret bool) error {
	repos, err := st.ListRepos(ctx)
	if err != nil {
		return err
	}
	legacy, tokens := 0, 0
	for _, r := range repos {
		if r.HasToken {
			tokens++
		}
		if r.URL != nil {
			continue
		}
		_, open, err := st.MergeDue(ctx, r.Hash)
		if err != nil {
			return err
		}
		if len(open) > 0 {
			legacy++
		}
	}
	if legacy > 0 {
		logger.Warn().Int("repos", legacy).
			Msg("repositories without a URL have open cards; their merge check no longer runs until a URL is added on the board (Repo setup)")
	}
	if tokens > 0 && !hasSecret {
		logger.Warn().Int("repos", tokens).Msg(secretEnv + " is not set; stored repository tokens cannot be decrypted")
	}
	return nil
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

func main() {
	loadDotEnv(".env")
	var cli CLI
	parser := kong.Must(&cli,
		kong.Name("cardout"),
		kong.Description("CardOut command-line tool."),
		kong.Vars{"version": "cardout " + version.String()},
		kong.UsageOnError(),
	)
	ctx, err := parser.Parse(os.Args[1:])
	parser.FatalIfErrorf(dbFlagHint(err))

	level := zerolog.InfoLevel
	if cli.Verbose > 0 {
		level = zerolog.DebugLevel
	}
	logger, err := newLogger(os.Getenv(logFormatEnv), os.Stderr, isTTY(os.Stderr), level)
	parser.FatalIfErrorf(err)

	logger.Debug().Int("verbose", cli.Verbose).Msg("debug logging enabled")
	logger.Info().Msgf("cardout %s started", version.String())

	ctx.Bind(logger)
	ctx.FatalIfErrorf(ctx.Run())
}

// logFormatEnv names the log format: console (the default) or json.
const logFormatEnv = "CARDOUT_LOG_FORMAT"

// newLogger returns the logger writing to w in format: "" or "console" for the human-readable
// lines (coloured when tty), "json" for one JSON object per line; any other format is an error.
func newLogger(format string, w io.Writer, tty bool, level zerolog.Level) (zerolog.Logger, error) {
	switch format {
	case "", "console":
		w = zerolog.ConsoleWriter{Out: w, NoColor: !tty}
	case "json":
	default:
		return zerolog.Logger{}, fmt.Errorf("%s=%q: want console or json", logFormatEnv, format)
	}
	return zerolog.New(w).Level(level).With().Timestamp().Logger(), nil
}

// loadDotEnv sets each variable of the optional file that the environment does not already set,
// as godotenv.Load does, except cloneServerEnv: clone takes its server from --server or the
// process environment only, so a .env in whatever directory it runs in cannot redirect the token.
func loadDotEnv(file string) {
	env, err := godotenv.Read(file)
	if err != nil {
		return
	}
	for k, v := range env {
		if _, set := os.LookupEnv(k); set || k == cloneServerEnv {
			continue
		}
		_ = os.Setenv(k, v)
	}
}

// dbFlagHint points a removed --db flag at the variable that replaced it.
func dbFlagHint(err error) error {
	if err != nil && (err.Error() == "unknown flag --db" || strings.HasPrefix(err.Error(), "unknown flag --db,")) {
		return fmt.Errorf("%w (the database is now set with %s and %s, in the environment or .env)", err, dbDSNEnv, dbDriverEnv)
	}
	return err
}

func isTTY(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
