package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/alecthomas/kong"
	"github.com/rs/zerolog"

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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := store.OpenSQLite(ctx, c.DB)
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
	logger.Info().Str("db", abs).Int64("schema", schema).Msg("database ready")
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
	return server.Run(ctx, c.Listen, server.New(logger, web.Assets(), st, opts...), logger, opts...)
}

func main() {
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
