// Bridges to the package's internals for its external tests.

package sse

import (
	"testing"
	"time"
)

// SetHeartbeat makes idle streams ping every d until the test ends.
func SetHeartbeat(t *testing.T, d time.Duration) {
	old := heartbeat
	heartbeat = d
	t.Cleanup(func() { heartbeat = old })
}
