// Command cardout runs the CardOut task board and the tools around it: serve, the board's export
// and import, the database's backup, restore and migrations, and clone for an agent's checkout.
package main

import (
	"os"

	"github.com/alecthomas/kong"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/version"
)

// CLI is the root of the command line: one field per command.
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
