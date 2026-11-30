package store

import (
	"context"
	"fmt"
	"sync"
)

// leaderLockID is the PostgreSQL session advisory lock that keeps a second
// cardout process from writing the same database. It is not a schema lock.
const leaderLockID int64 = 0x636172646F7574 // "cardout"

// AcquireLeader blocks until this process is the only writer of cfg, or ctx ends.
// The returned function releases the lock; it is safe to call more than once.
// The caller must release only after the database is closed, so the next process
// cannot open it while this one still writes.
func AcquireLeader(ctx context.Context, cfg Config) (func(), error) {
	return lockLeader(ctx, cfg, true)
}

// TryLeader takes the leader lock without waiting. When another process holds it,
// the error has code Busy.
func TryLeader(ctx context.Context, cfg Config) (func(), error) {
	return lockLeader(ctx, cfg, false)
}

func lockLeader(ctx context.Context, cfg Config, block bool) (func(), error) {
	switch cfg.Driver {
	case "sqlite", "":
		if cfg.DSN == "" {
			return nil, fmt.Errorf("sqlite leader lock needs a database path")
		}
		return lockFile(ctx, cfg.DSN+".leader.lock", block)
	case "postgres":
		if cfg.DSN == "" {
			return nil, fmt.Errorf("postgres leader lock needs a DSN")
		}
		return lockPostgres(ctx, cfg.DSN, block)
	default:
		return nil, fmt.Errorf("unknown database driver %q", cfg.Driver)
	}
}

func releaseOnce(fn func()) func() {
	var once sync.Once
	return func() { once.Do(fn) }
}
