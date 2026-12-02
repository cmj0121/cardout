package server

import (
	"context"
	"sync/atomic"
	"testing"
)

// TestFairPoolRerunWhileFinishing: a rerun asked for while the job is finishing always runs it
// once more, however the ask and the end interleave.
func TestFairPoolRerunWhileFinishing(t *testing.T) {
	ctx := context.Background()
	for i := range 20000 {
		p := newFairPool(1)
		var asked, seen atomic.Bool
		started, release := make(chan struct{}), make(chan struct{})
		var first atomic.Bool
		first.Store(true)
		job := func() {
			if asked.Load() {
				seen.Store(true)
			}
			if first.CompareAndSwap(true, false) {
				close(started)
				<-release
			}
		}
		p.run(ctx, 1, "k", false, job)
		<-started
		close(release)
		asked.Store(true)
		p.run(ctx, 1, "k", true, job)
		p.wait()
		if !seen.Load() {
			t.Fatalf("round %d: the rerun asked for while the job finished never ran", i)
		}
	}
}
