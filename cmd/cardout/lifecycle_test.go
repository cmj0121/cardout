package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/safego"
)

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

func TestFollowLeaderLost(t *testing.T) {
	base := watchSignals(signals(t), zerolog.Nop())
	lost := make(chan error, 1)
	lc, done := followLeader(base, lost, zerolog.Nop())
	gone := errors.New("connection reset")
	lost <- gone
	waitDone(t, lc.drain, "drain after loss")
	waitDone(t, lc.stop, "stop after loss")
	if !lc.flag.Draining() {
		t.Fatal("readiness still up after the leader lock was lost")
	}
	if base.stop.Err() != nil {
		t.Fatal("the signal lifecycle was stopped too")
	}
	if err := done(); !errors.Is(err, gone) {
		t.Fatalf("done() = %v, want the loss", err)
	}
}

func TestFollowLeaderHeld(t *testing.T) {
	lc, done := followLeader(watchSignals(signals(t), zerolog.Nop()), make(chan error), zerolog.Nop())
	if lc.drain.Err() != nil || lc.stop.Err() != nil || lc.flag.Draining() {
		t.Fatal("lifecycle ended while the lock is held")
	}
	if err := done(); err != nil {
		t.Fatalf("done() = %v", err)
	}
}

// TestFollowLeaderLogsPanicStack: a leader ping that panicked arrives as a loss carrying the
// panic, and its stack is logged before the server stops.
func TestFollowLeaderLogsPanicStack(t *testing.T) {
	var buf bytes.Buffer
	lost := make(chan error, 1)
	lc, done := followLeader(watchSignals(signals(t), zerolog.Nop()), lost, zerolog.New(&buf))
	lost <- fmt.Errorf("leader lock lost: %w", safego.Call("leader ping", func() { panic("ping boom") }))
	waitDone(t, lc.stop, "stop after a panicked ping")
	err := done()
	if p, ok := errors.AsType[*safego.PanicError](err); !ok || p.Value != "ping boom" {
		t.Fatalf("done() = %v", err)
	}
	if l := buf.String(); !strings.Contains(l, `"goroutine":"leader ping"`) || !strings.Contains(l, `"stack":"goroutine `) ||
		!strings.Contains(l, "leader lock lost") {
		t.Fatalf("log = %s", l)
	}
}
