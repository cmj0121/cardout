// The leader lock of a SQLite file where flock does not exist.

//go:build !unix

package sqlstore

import "context"

// lockFile is a no-op where flock does not exist. Docker runs on Linux, which takes the lock.
func lockFile(context.Context, string, bool) (func(), error) {
	return func() {}, nil
}
