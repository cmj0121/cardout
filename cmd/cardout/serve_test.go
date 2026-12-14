package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// startAborted runs c with a drain begun, so a valid configuration returns context.Canceled before serving.
func startAborted(t *testing.T, c ServeCmd, logger zerolog.Logger) error {
	t.Helper()
	sigs := signals(t)
	lc := watchSignals(sigs, zerolog.Nop())
	send(t, sigs, syscall.SIGTERM)
	waitDone(t, lc.drain, "drain")
	c.DataDir = t.TempDir()
	return c.run(lc, logger)
}

func TestSecretIsNotAFlag(t *testing.T) {
	var cli CLI
	p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse([]string{"serve", "--secret", "x"}); err == nil {
		t.Fatal("serve --secret was accepted")
	}
	var help bytes.Buffer
	p.Stdout = &help
	_, _ = p.Parse([]string{"serve", "--help"})
	if strings.Contains(help.String(), "--secret") || !strings.Contains(help.String(), "CARDOUT_SECRET") {
		t.Fatalf("help = %s", help.String())
	}
}

func TestServeStartupErrorStopsMergeCheck(t *testing.T) {
	st, err := sqlstore.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "cardout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	done := make(chan error, 1)
	go func() {
		done <- serve(watchSignals(signals(t), zerolog.Nop()), "not-an-address", st, zerolog.Nop())
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("serve with a bad listen address returned nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after a startup error")
	}
}

// addrWriter receives the address from the "listening on" log line.
type addrWriter chan string

func (w addrWriter) Write(p []byte) (int, error) {
	var l struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(p, &l) == nil {
		if addr, ok := strings.CutPrefix(l.Message, "listening on http://"); ok {
			w <- addr
		}
	}
	return len(p), nil
}

func TestServeDrain(t *testing.T) {
	longDrain(t)
	st, err := sqlstore.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "cardout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	repo, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/t/a"})
	if err != nil {
		t.Fatal(err)
	}
	sigs := signals(t)
	lc := watchSignals(sigs, zerolog.Nop())
	addrs := make(addrWriter, 1)
	done := make(chan error, 1)
	go func() { done <- serve(lc, "127.0.0.1:0", st, zerolog.New(addrs)) }()
	var base string
	select {
	case addr := <-addrs:
		base = "http://" + addr
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not start listening")
	}
	events := base + "/api/v1/repos/" + repo.Hash + "/events"

	stream, err := http.Get(events)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.StatusCode != http.StatusOK {
		t.Fatalf("event stream before the drain: status %d", stream.StatusCode)
	}

	send(t, sigs, syscall.SIGTERM)
	waitDone(t, lc.drain, "drain")
	for _, tt := range []struct {
		path string
		code int
		body string
	}{
		{"/healthz", http.StatusOK, `{"status":"ok"}`},
		{"/readyz", http.StatusServiceUnavailable, `{"status":"draining"}`},
		{"/api/version", http.StatusOK, ""},
		{events[len(base):], http.StatusServiceUnavailable, ""},
	} {
		resp, err := http.Get(base + tt.path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tt.code || (tt.body != "" && string(body) != tt.body) {
			t.Errorf("draining: GET %s = %d %s, want %d %s", tt.path, resp.StatusCode, body, tt.code, tt.body)
		}
	}

	ended := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, stream.Body)
		close(ended)
	}()
	start := time.Now()
	send(t, sigs, syscall.SIGINT)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after the second signal")
	}
	if d := time.Since(start); d >= 5*time.Second {
		t.Fatalf("shutdown took %v", d)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("event stream still open after shutdown")
	}
}

func TestRunAbortsOnSignalDuringStartup(t *testing.T) {
	for _, k := range []string{secretEnv, secretPreviousEnv, githubClientIDEnv, githubClientSecretEnv, githubCallbackEnv, dbDriverEnv} {
		t.Setenv(k, "")
	}
	t.Setenv(dbDSNEnv, filepath.Join(t.TempDir(), "cardout.db"))
	sigs := signals(t)
	lc := watchSignals(sigs, zerolog.Nop())
	send(t, sigs, syscall.SIGTERM)
	waitDone(t, lc.drain, "drain")
	c := ServeCmd{Listen: "127.0.0.1:0", DataDir: t.TempDir()}
	if err := c.run(lc, zerolog.Nop()); !errors.Is(err, context.Canceled) {
		t.Fatalf("run after a startup signal = %v, want context.Canceled", err)
	}
}
