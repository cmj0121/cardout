package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/alecthomas/kong"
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
	Serve   ServeCmd         `cmd:"" help:"Run the CardOut web server (loopback only unless --public-url is set)."`
}

type ServeCmd struct {
	Listen    string `default:"127.0.0.1:8080" help:"Address to listen on; must be loopback unless --public-url is set."`
	DB        string `name:"db" default:"cardout.db" help:"SQLite database file (created and migrated on start)."`
	PublicURL string `name:"public-url" help:"Public origin for robots.txt, sitemaps and canonical links (e.g. https://cards.example.com); allows a non-loopback --listen where remote clients (and any request for that host) reach only robots.txt, sitemaps and /r/<hash>. No TLS built in; a proxy in front must set Host to the public host, should reject other Hosts and must add a forwarding header such as X-Forwarded-For (requests carrying one are limited to the same paths)."`
	Demo      bool   `help:"Seed demo repositories and cards when the database is empty."`
	DataDir   string `name:"data-dir" default:"cardout-data" help:"Directory for server data such as the git caches of non-GitHub repositories (created 0700)."`
	Secret    string `env:"CARDOUT_SECRET" help:"Master secret (at least 32 bytes, e.g. openssl rand -hex 32) that encrypts stored GitHub tokens; also read from .env. Without it no token can be stored."`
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
	box, err := secret.New(c.Secret)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return err
	}
	opts = append(opts, server.WithReader(gitsrc.New(c.DataDir, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := store.OpenSQLite(ctx, c.DB, store.WithSecret(box))
	if err != nil {
		return err
	}
	defer st.Close()
	abs, err := filepath.Abs(c.DB)
	if err != nil {
		return err
	}
	schema, err := st.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	logger.Info().Str("db", abs).Int64("schema", schema).Bool("tokens", box != nil).Msg("database ready")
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
	ctx := kong.Parse(&cli,
		kong.Name("cardout"),
		kong.Description("CardOut command-line tool."),
		kong.Vars{"version": "cardout " + version.String()},
		kong.UsageOnError(),
	)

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

func isTTY(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
