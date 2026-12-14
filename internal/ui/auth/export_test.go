// Bridges to the package's internals for its external tests.

package auth

import (
	"testing"
	"time"
)

// SetNow makes fn the clock of pending logins until the test ends.
func SetNow(t *testing.T, fn func() time.Time) {
	old := authNow
	authNow = fn
	t.Cleanup(func() { authNow = old })
}
