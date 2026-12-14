package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/safego"
)

func TestPostgresLeaderLock(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	cfg := testDB(t)
	ctx := context.Background()
	release, err := TryLeader(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := TryLeader(ctx, cfg); core.CodeOf(err) != core.Busy {
		t.Fatalf("second lock = %v, want busy", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := AcquireLeader(ctx, cfg)
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("AcquireLeader succeeded after cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AcquireLeader did not return on cancel")
	}
}

// terminateLeader ends the PostgreSQL session that holds the leader lock, as a failover,
// a restart or an idle-session timeout would.
func terminateLeader(t *testing.T) {
	t.Helper()
	admin, err := sql.Open("pgx", os.Getenv(pgDSNEnv))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var ended bool
	err = admin.QueryRow(`SELECT pg_terminate_backend(pid) FROM pg_locks
		WHERE locktype = 'advisory' AND granted AND objsubid = 1
		AND ((classid::bigint << 32) | objid::bigint) = $1`, leaderLockID).Scan(&ended)
	if err != nil || !ended {
		t.Fatalf("terminate the leader session: %v, %v", ended, err)
	}
}

func TestPostgresLeaderLost(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	defer func(d time.Duration) { leaderPingInterval = d }(leaderPingInterval)
	leaderPingInterval = 100 * time.Millisecond
	cfg := testDB(t)
	release, lost, err := AcquireLeader(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	select {
	case err := <-lost:
		t.Fatalf("lost while held: %v", err)
	case <-time.After(3 * leaderPingInterval):
	}
	terminateLeader(t)
	select {
	case err := <-lost:
		if err == nil {
			t.Fatal("lost sent a nil error")
		}
	case <-time.After(10 * leaderPingInterval):
		t.Fatal("the lost lock was not noticed within the ping interval")
	}
	again, err := TryLeader(context.Background(), cfg)
	if err != nil {
		t.Fatalf("lock after loss: %v", err)
	}
	again()
}

func TestPostgresLeaderReleaseStopsPing(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	defer func(d time.Duration) { leaderPingInterval = d }(leaderPingInterval)
	leaderPingInterval = 20 * time.Millisecond
	release, lost, err := AcquireLeader(context.Background(), testDB(t))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * leaderPingInterval)
	release()
	select {
	case err := <-lost:
		t.Fatalf("released lock reported lost: %v", err)
	case <-time.After(5 * leaderPingInterval):
	}
}

// TestPostgresLeaderPingPanic: a ping that panics is a lost lock carrying the panic, not a crash.
func TestPostgresLeaderPingPanic(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	defer func(d time.Duration) { leaderPingInterval = d }(leaderPingInterval)
	leaderPingInterval = 20 * time.Millisecond
	defer func(p func(context.Context, *pgx.Conn) error) { ping = p }(ping)
	ping = func(context.Context, *pgx.Conn) error { panic("ping boom") }
	release, lost, err := AcquireLeader(context.Background(), testDB(t))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	select {
	case err := <-lost:
		if p, ok := errors.AsType[*safego.PanicError](err); !ok || p.Value != "ping boom" {
			t.Fatalf("lost = %v", err)
		}
	case <-time.After(50 * leaderPingInterval):
		t.Fatal("the panicked ping was not reported")
	}
}

// The leader lock names its database: without one, or on an unknown driver, nothing is locked.
func TestLeaderLockNeedsADatabase(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		cfg  Config
		want string
	}{
		{Config{Driver: "sqlite"}, "sqlite leader lock needs a database path"},
		{Config{}, "sqlite leader lock needs a database path"},
		{Config{Driver: "postgres"}, "postgres leader lock needs a DSN"},
		{Config{Driver: "mysql", DSN: "x"}, `unknown database driver "mysql"`},
	} {
		release, err := TryLeader(ctx, tc.cfg)
		if err == nil || err.Error() != tc.want || release != nil {
			t.Errorf("TryLeader(%+v) = %v, want %q and no lock", tc.cfg, err, tc.want)
		}
		release, lost, err := AcquireLeader(ctx, tc.cfg)
		if err == nil || err.Error() != tc.want || release != nil || lost != nil {
			t.Errorf("AcquireLeader(%+v) = %v, want %q and no lock", tc.cfg, err, tc.want)
		}
	}
}

// A PostgreSQL that cannot be reached fails the lock instead of waiting for it, even when blocking.
func TestPostgresLeaderUnreachable(t *testing.T) {
	ctx := context.Background()
	for _, dsn := range []string{"postgres://%zz", refusedPG} {
		release, lost, err := AcquireLeader(ctx, Config{Driver: "postgres", DSN: dsn})
		if err == nil || !strings.HasPrefix(err.Error(), "leader lock: ") || release != nil || lost != nil {
			t.Errorf("AcquireLeader(%s) = %v, want a leader lock error and no lock", dsn, err)
		}
		if _, err := TryLeader(ctx, Config{Driver: "postgres", DSN: dsn}); err == nil || core.CodeOf(err) == core.Busy {
			t.Errorf("TryLeader(%s) = %v, want a connection error, not Busy", dsn, err)
		}
	}
}
