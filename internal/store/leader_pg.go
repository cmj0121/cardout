package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// lockPostgres holds a session advisory lock on its own connection for the life of the process.
// Closing that connection releases the lock. Goose's migration lock uses a different id.
func lockPostgres(ctx context.Context, dsn string, block bool) (func(), error) {
	pc, err := pgConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("leader lock: %w", err)
	}
	conn, err := pgx.ConnectConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("leader lock: %w", err)
	}
	if block {
		if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", leaderLockID); err != nil {
			conn.Close(context.Background())
			return nil, err
		}
	} else {
		var got bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", leaderLockID).Scan(&got); err != nil {
			conn.Close(context.Background())
			return nil, err
		}
		if !got {
			conn.Close(context.Background())
			return nil, fail(Busy, "another cardout process holds the database lock")
		}
	}
	return releaseOnce(func() {
		ctx := context.Background()
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", leaderLockID)
		conn.Close(ctx)
	}), nil
}
