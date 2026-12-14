//go:build unix

// The leader lock of a SQLite file: an exclusive flock on a side file.

package sqlstore

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/cmj0121/cardout/internal/core"
)

// lockFile is an exclusive flock so two processes cannot write one SQLite file.
// The lock is on a side file, not the database, so SQLite can keep its own locks.
func lockFile(ctx context.Context, path string, block bool) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return releaseOnce(func() {
				// Closing the file drops the lock even when the unlock fails, and the
				// release has no caller left to report either error to.
				_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
				_ = f.Close()
			}), nil
		}
		if !errors.Is(err, unix.EAGAIN) && !errors.Is(err, unix.EWOULDBLOCK) {
			closeQuietly(f)
			return nil, err
		}
		if !block {
			closeQuietly(f)
			return nil, core.Errorf(core.Busy, "another cardout process holds the database lock")
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			closeQuietly(f)
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
