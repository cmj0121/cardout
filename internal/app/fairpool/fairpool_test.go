package fairpool

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

// TestFairPoolRerunWhileFinishing: a rerun asked for while the job is finishing always runs it
// once more, however the ask and the end interleave.
func TestFairPoolRerunWhileFinishing(t *testing.T) {
	ctx := context.Background()
	for i := range 20000 {
		p := New(1)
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
		p.Run(ctx, 1, "k", false, job)
		<-started
		close(release)
		asked.Store(true)
		p.Run(ctx, 1, "k", true, job)
		p.Wait()
		if !seen.Load() {
			t.Fatalf("round %d: the rerun asked for while the job finished never ran", i)
		}
	}
}

func TestFairPool(t *testing.T) {
	p := New(0)
	if p.share != DefaultShare {
		t.Fatalf("share = %d, want the default %d", p.share, DefaultShare)
	}
	ctx := context.Background()
	gate, started := make(chan struct{}), make(chan struct{}, 2)
	var mu sync.Mutex
	runs := 0
	job := func() {
		started <- struct{}{}
		<-gate
		mu.Lock()
		runs++
		mu.Unlock()
	}
	if !p.Run(ctx, 1, "k", false, job) {
		t.Fatal("first run not started")
	}
	<-started // a rerun asked for before the job starts is the job itself
	if p.Run(ctx, 1, "k", false, job) {
		t.Fatal("a busy key started again")
	}
	if p.Run(ctx, 1, "k", true, job) {
		t.Fatal("a busy key with rerun started a second job")
	}
	close(gate)
	p.Wait()
	if runs != 2 {
		t.Fatalf("runs = %d, want 2 (the job, then once more for the rerun)", runs)
	}

	// a job still waiting for a slot when ctx ends does not run
	cctx, cancel := context.WithCancel(ctx)
	hold, holding := make(chan struct{}), make(chan struct{})
	p = New(1)
	p.Run(cctx, 1, "a", false, func() { close(holding); <-hold })
	<-holding // "a" has the only slot, so "b" can only wait for it
	var ran atomic.Bool
	p.Run(cctx, 1, "b", false, func() { ran.Store(true) })
	cancel()
	close(hold)
	p.Wait()
	if ran.Load() {
		t.Fatal("a job ran after its context ended")
	}
}
