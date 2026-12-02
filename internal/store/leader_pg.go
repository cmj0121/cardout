package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// leaderPingInterval is how often the lock connection is pinged; a failed ping means the
// session, and with it the lock, is gone.
var leaderPingInterval = 5 * time.Second

// lockPostgres holds a session advisory lock on its own connection for the life of the process.
// Closing that connection releases the lock. Goose's migration lock uses a different id.
// The connection is pinged every leaderPingInterval; the first failure is sent on lost.
func lockPostgres(ctx context.Context, dsn string, block bool) (func(), <-chan error, error) {
	pc, err := pgConfig(dsn)
	if err != nil {
		return nil, nil, fmt.Errorf("leader lock: %w", err)
	}
	conn, err := pgx.ConnectConfig(ctx, pc)
	if err != nil {
		return nil, nil, fmt.Errorf("leader lock: %w", err)
	}
	// drop closes conn on a path that already returns an error, or when releasing; closing
	// the session ends the lock even when the unlock fails, so neither error adds anything.
	drop := func() { _ = conn.Close(context.Background()) }
	if block {
		if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", leaderLockID); err != nil {
			drop()
			return nil, nil, err
		}
	} else {
		var got bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", leaderLockID).Scan(&got); err != nil {
			drop()
			return nil, nil, err
		}
		if !got {
			drop()
			return nil, nil, fail(Busy, "another cardout process holds the database lock")
		}
	}
	lost := make(chan error, 1)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(leaderPingInterval)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			pctx, cancel := context.WithTimeout(context.Background(), leaderPingInterval)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				lost <- fmt.Errorf("leader lock lost: %w", err)
				return
			}
		}
	}()
	return releaseOnce(func() {
		close(stop)
		// conn is not safe for concurrent use; wait until the pinger has let go of it.
		<-done
		_, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", leaderLockID) // drop ends the lock anyway
		drop()
	}), lost, nil
}
