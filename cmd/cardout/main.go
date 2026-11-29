package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/alecthomas/kong"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/joho/godotenv"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/server"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/version"
	"github.com/cmj0121/cardout/web"
)

type CLI struct {
	Version kong.VersionFlag `help:"Print version information and exit."`
	Verbose int              `short:"v" type:"counter" help:"Increase log verbosity (-v for debug)."`
	Serve   ServeCmd         `cmd:"" help:"Run the CardOut web server (loopback only unless --public-url is set). The master secret that encrypts stored GitHub tokens (at least 32 bytes, e.g. openssl rand -hex 32) is read from the CARDOUT_SECRET environment variable or .env only; without it no token can be stored. The database is chosen by CARDOUT_DB_DRIVER (sqlite, the default, or postgres) and CARDOUT_DB_DSN (the SQLite file, default cardout.db; required for postgres, e.g. postgres://user:pass@host:5432/cardout), read from the environment or .env only."`
}

type ServeCmd struct {
	Listen    string `default:"127.0.0.1:8080" help:"Address to listen on; must be loopback unless --public-url is set."`
	PublicURL string `name:"public-url" help:"Public origin for robots.txt, sitemaps and canonical links (e.g. https://cards.example.com); allows a non-loopback --listen where remote clients (and any request for that host) reach only robots.txt, sitemaps and /r/<hash>. No TLS built in; a proxy in front must set Host to the public host, should reject other Hosts and must add a forwarding header such as X-Forwarded-For (requests carrying one are limited to the same paths)."`
	Demo      bool   `help:"Seed demo repositories and cards when the database is empty."`
	DataDir   string `name:"data-dir" default:"cardout-data" help:"Directory for server data such as the git caches of non-GitHub repositories (created 0700)."`
}

func (c *ServeCmd) Run(logger zerolog.Logger) error {
	var opts []server.Option
	if c.PublicURL != "" {
		u, err := server.ParsePublicURL(c.PublicURL)
		if err != nil {
			return err
		}
		opts = append(opts, server.WithPublicURL(u))
	}
	box, err := secret.New(os.Getenv(secretEnv))
	if err != nil {
		return err
	}
	if err := os.Unsetenv(secretEnv); err != nil {
		return err
	}
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return err
	}
	opts = append(opts, server.WithReader(gitsrc.New(c.DataDir, nil, logger)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	st, err := openDB(ctx, cfg, box, logger)
	if err != nil {
		return err
	}
	defer st.Close()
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
	return serve(ctx, c.Listen, st, logger, opts...)
}

// secretEnv names the master secret; it is read from the environment (or .env) only, never a
// flag, so it does not show in the process list.
const secretEnv = "CARDOUT_SECRET"

// dbDriverEnv and dbDSNEnv choose the database; like the secret they are environment-only, so
// a DSN password does not show in the process list.
const (
	dbDriverEnv = "CARDOUT_DB_DRIVER"
	dbDSNEnv    = "CARDOUT_DB_DSN"
)

// dbConfig reads the database settings from the environment and removes the DSN from it.
func dbConfig() (store.Config, error) {
	cfg := store.Config{Driver: os.Getenv(dbDriverEnv), DSN: os.Getenv(dbDSNEnv)}
	if err := os.Unsetenv(dbDSNEnv); err != nil {
		return store.Config{}, err
	}
	switch cfg.Driver {
	case "", "sqlite":
		cfg.Driver = "sqlite"
		if cfg.DSN == "" {
			cfg.DSN = "cardout.db"
		}
	case "postgres":
		if cfg.DSN == "" {
			return store.Config{}, errors.New(dbDSNEnv + " is required when " + dbDriverEnv + "=postgres")
		}
		if _, err := pgconn.ParseConfig(cfg.DSN); err != nil {
			return store.Config{}, errors.New(dbDSNEnv + " is not a valid PostgreSQL DSN") // pgx's error may quote the password
		}
	default:
		return store.Config{}, fmt.Errorf("%s=%q is not supported; use sqlite or postgres", dbDriverEnv, cfg.Driver)
	}
	return cfg, nil
}

// openDB opens and migrates the database cfg names and logs where it is, with any password redacted.
func openDB(ctx context.Context, cfg store.Config, box *secret.Box, logger zerolog.Logger) (*store.SQL, error) {
	where := redactDSN(cfg.DSN)
	if cfg.Driver == "sqlite" {
		abs, err := filepath.Abs(cfg.DSN)
		if err != nil {
			return nil, err
		}
		where = abs
	}
	st, err := store.Open(ctx, cfg, store.WithSecret(box))
	if err != nil {
		return nil, fmt.Errorf("open %s database %s: %w", cfg.Driver, where, err)
	}
	schema, err := st.SchemaVersion(ctx)
	if err != nil {
		st.Close()
		return nil, err
	}
	logger.Info().Str("driver", cfg.Driver).Str("db", where).Int64("schema", schema).Bool("tokens", box != nil).Msg("database ready")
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

// upgradeWarnings logs what an upgrade left for the operator: legacy repositories (no URL)
// with open cards, which the server-side merge check cannot read, and stored tokens that
// cannot be decrypted because no secret is set.
func upgradeWarnings(ctx context.Context, st store.Store, logger zerolog.Logger, hasSecret bool) error {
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

// serve runs the server with the scheduled merge check until ctx is done or the server fails;
// either way the merge check is stopped and has returned before serve does.
func serve(ctx context.Context, listen string, st store.Store, logger zerolog.Logger, opts ...server.Option) error {
	loop, cancel := context.WithCancel(ctx)
	var checks sync.WaitGroup
	defer func() {
		cancel()
		checks.Wait()
	}()
	h := server.New(logger, web.Assets(), st, append(opts, server.WithMergeCheck(loop, &checks))...)
	return server.Run(ctx, listen, h, logger, opts...)
}

func main() {
	_ = godotenv.Load()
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
	logger := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, NoColor: !isTTY(os.Stderr)}).
		Level(level).With().Timestamp().Logger()

	logger.Debug().Int("verbose", cli.Verbose).Msg("debug logging enabled")
	logger.Info().Msgf("cardout %s started", version.String())

	ctx.Bind(logger)
	ctx.FatalIfErrorf(ctx.Run())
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
