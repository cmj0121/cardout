package sqlstore

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// TestPostgresLeaderFenceSwitchover: once the old leader's lock session ends and a new process takes
// the lock and opens the store, every write of the old process fails with Busy and none commits.
func TestPostgresLeaderFenceSwitchover(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	ctx := context.Background()
	cfg := testDB(t)
	release, _, err := AcquireLeader(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	old := openConfig(t, cfg, WithLeaderFence())
	addRepo(t, old, repoA, "alpha")

	terminateLeader(t) // the old process has not noticed yet: its ping has not run
	again, err := TryLeader(ctx, cfg)
	if err != nil {
		t.Fatalf("new leader lock: %v", err)
	}
	defer again()
	next := openConfig(t, cfg, WithLeaderFence())

	old.rand = hashRand(repoB)
	_, err = old.CreateRepo(ctx, core.NewRepo{URL: testURL(repoB), Name: "beta"})
	wantCode(t, err, core.Busy)
	if !strings.Contains(err.Error(), "no longer the leader") {
		t.Fatalf("old leader's write error = %v", err)
	}
	var n int
	if err := next.db.QueryRow("SELECT COUNT(*) FROM repos WHERE hash = $1", repoB).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the old leader's write committed: %d rows, %v", n, err)
	}
	addRepo(t, next, repoB, "beta")
}

// TestPostgresLeaderFenceWaitsForWrite: the new leader's epoch bump waits for a write the old
// leader has in flight, which commits first; the old leader's next write is refused.
func TestPostgresLeaderFenceWaitsForWrite(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	ctx := context.Background()
	cfg := testDB(t)
	old := openConfig(t, cfg, WithLeaderFence())
	inside, finish := make(chan struct{}), make(chan struct{})
	wrote := make(chan error, 1)
	go func() {
		wrote <- old.write(ctx, reposLock, func(*sql.Tx) error {
			close(inside)
			<-finish
			return nil
		})
	}()
	<-inside
	opened := make(chan *SQL, 1)
	go func() {
		s, err := Open(ctx, cfg, WithLeaderFence())
		if err != nil {
			t.Error(err)
		}
		opened <- s
	}()
	select {
	case <-opened:
		t.Fatal("the new leader took its epoch while the old leader's write was in flight")
	case <-time.After(200 * time.Millisecond):
	}
	close(finish)
	if err := <-wrote; err != nil {
		t.Fatalf("the old leader's write in flight: %v", err)
	}
	next := <-opened
	if next == nil {
		t.FailNow()
	}
	defer next.Close()
	err := old.write(ctx, reposLock, func(*sql.Tx) error { return nil })
	wantCode(t, err, core.Busy)
	if err := next.write(ctx, reposLock, func(*sql.Tx) error { return nil }); err != nil {
		t.Fatalf("new leader's write: %v", err)
	}
}

// TestLeaderFenceOnlyLeaderBumps: a store opened without WithLeaderFence, as export opens one,
// leaves the leader's epoch alone, so the leader keeps writing.
func TestLeaderFenceOnlyLeaderBumps(t *testing.T) {
	cfg := testDB(t)
	leader := openConfig(t, cfg, WithLeaderFence())
	openConfig(t, cfg)
	addRepo(t, leader, repoA, "alpha")
	var epoch int64
	if err := leader.db.QueryRow("SELECT epoch FROM leader_fence WHERE id = 1").Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	want := int64(1)
	if backend == "sqlite" {
		want = 0 // a SQLite file lock cannot be lost: the epoch is never taken
	}
	if epoch != want || leader.epoch != want {
		t.Fatalf("epoch = %d, store holds %d, want %d", epoch, leader.epoch, want)
	}
}
