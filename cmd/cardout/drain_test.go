package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

func TestMain(m *testing.M) {
	drainTimeout = 0
	os.Exit(m.Run())
}

// longDrain makes the drain outlast the test, so only a second signal ends it.
func longDrain(t *testing.T) {
	old := drainTimeout
	drainTimeout = time.Hour
	t.Cleanup(func() { drainTimeout = old })
}

// signals returns a buffered signal source, closed when the test ends.
func signals(t *testing.T) chan os.Signal {
	sigs := make(chan os.Signal, 2)
	t.Cleanup(func() { close(sigs) })
	return sigs
}

func send(t *testing.T, sigs chan<- os.Signal, sig os.Signal) {
	t.Helper()
	select {
	case sigs <- sig:
	case <-time.After(time.Second):
		t.Fatalf("sending %v blocked", sig)
	}
}

func waitDone(t *testing.T, ctx context.Context, what string) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not happen", what)
	}
}

func TestWatchSignalsDrainThenStop(t *testing.T) {
	sigs := signals(t)
	lc := watchSignals(sigs, zerolog.Nop())
	if lc.flag.Draining() || lc.drain.Err() != nil || lc.stop.Err() != nil {
		t.Fatal("lifecycle began before any signal")
	}
	send(t, sigs, syscall.SIGTERM)
	waitDone(t, lc.drain, "drain")
	if !lc.flag.Draining() {
		t.Fatal("drain begun but the flag is not set")
	}
	waitDone(t, lc.stop, "stop after drainTimeout")
	for range 4 {
		send(t, sigs, syscall.SIGINT)
	}
}

func TestWatchSignalsSecondSignalSkipsDrain(t *testing.T) {
	longDrain(t)
	sigs := signals(t)
	lc := watchSignals(sigs, zerolog.Nop())
	send(t, sigs, syscall.SIGTERM)
	waitDone(t, lc.drain, "drain")
	select {
	case <-lc.stop.Done():
		t.Fatal("stopped before drainTimeout or a second signal")
	case <-time.After(50 * time.Millisecond):
	}
	send(t, sigs, syscall.SIGINT)
	waitDone(t, lc.stop, "stop on the second signal")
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
