package main

import (
	"os"

	"github.com/alecthomas/kong"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/version"
)

type CLI struct {
	Version kong.VersionFlag `help:"Print version information and exit."`
	Verbose int              `short:"v" type:"counter" help:"Increase log verbosity (-v for debug)."`
}

func main() {
	var cli CLI
	kong.Parse(&cli,
		kong.Name("cardout"),
		kong.Description("CardOut command-line tool."),
		kong.Vars{"version": "cardout " + version.String()},
	)

	level := zerolog.InfoLevel
	if cli.Verbose > 0 {
		level = zerolog.DebugLevel
	}
	logger := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, NoColor: !isTTY(os.Stderr)}).
		Level(level).With().Timestamp().Logger()

	logger.Debug().Int("verbose", cli.Verbose).Msg("debug logging enabled")
	logger.Info().Msgf("cardout %s started", version.String())
}

func isTTY(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
