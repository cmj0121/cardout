// The logger every command writes to, in the console or the JSON format.

package main

import (
	"fmt"
	"io"
	"os"

	"github.com/rs/zerolog"
)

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

func isTTY(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
