package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestNewLoggerJSON(t *testing.T) {
	var buf bytes.Buffer
	logger, err := newLogger("json", &buf, true, zerolog.InfoLevel)
	if err != nil {
		t.Fatal(err)
	}
	logger.Info().Str("repo", "A1").Msg("hello")
	logger.Debug().Msg("hidden")
	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("log = %q: %v", buf.String(), err)
	}
	if line["level"] != "info" || line["message"] != "hello" || line["repo"] != "A1" || line["time"] == nil {
		t.Fatalf("log = %v", line)
	}
}

// TestNewLoggerConsole: unset and console keep the human-readable lines, uncoloured off a tty.
func TestNewLoggerConsole(t *testing.T) {
	for _, format := range []string{"", "console"} {
		var buf bytes.Buffer
		logger, err := newLogger(format, &buf, false, zerolog.DebugLevel)
		if err != nil {
			t.Fatal(err)
		}
		logger.Debug().Str("repo", "A1").Msg("hello")
		out := buf.String()
		if json.Valid(buf.Bytes()) || !strings.Contains(out, "DBG") || !strings.Contains(out, "hello") ||
			!strings.Contains(out, "repo=A1") || strings.Contains(out, "\x1b[") {
			t.Fatalf("format %q: log = %q", format, out)
		}
	}
}

func TestNewLoggerRejectsUnknown(t *testing.T) {
	if _, err := newLogger("logfmt", &bytes.Buffer{}, false, zerolog.InfoLevel); err == nil ||
		!strings.Contains(err.Error(), "CARDOUT_LOG_FORMAT") {
		t.Fatalf("err = %v", err)
	}
}

func TestIsTTY(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "plain")
	if err != nil {
		t.Fatal(err)
	}
	if isTTY(f) {
		t.Fatal("a regular file is a TTY")
	}
	f.Close()
	if isTTY(f) {
		t.Fatal("a closed file is a TTY")
	}
}
