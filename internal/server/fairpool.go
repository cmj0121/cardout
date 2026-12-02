package server

import (
	"context"
	"sync"
)

// DefaultWorkerShare is how many background jobs of one kind (merge checks, issue syncs) one
// workspace runs at a time when WithWorkerShare is not given.
const DefaultWorkerShare = 2

// WithWorkerShare sets how many merge checks, and how many issue syncs, one workspace runs at a
// time; n below 1 keeps DefaultWorkerShare.
func WithWorkerShare(n int) Option {
	return func(o *options) { o.workerShare = n }
}

// fairPool runs background jobs with at most share of them at a time per workspace, so a
// workspace with many or slow repositories holds only its own slots and never another's.
// A job whose key is already queued or running is not queued again; asked for with rerun while
// it is, it runs once more afterwards, so what changed meanwhile is not missed.
type fairPool struct {
	share int

	mu    sync.Mutex
	slots map[int64]chan struct{} // workspace id -> its slots in use
	busy  map[string]bool         // keys queued or running
	again map[string]bool         // running keys asked for again
	wg    sync.WaitGroup
}

func newFairPool(share int) *fairPool {
	if share < 1 {
		share = DefaultWorkerShare
	}
	return &fairPool{share: share, slots: map[int64]chan struct{}{}, busy: map[string]bool{}, again: map[string]bool{}}
}

// run starts fn once workspace ws has a free slot, unless ctx ends first. When key is already
// queued or running it starts nothing and reports false; with rerun, that job runs once more.
func (p *fairPool) run(ctx context.Context, ws int64, key string, rerun bool, fn func()) bool {
	p.mu.Lock()
	if p.busy[key] {
		p.again[key] = p.again[key] || rerun
		p.mu.Unlock()
		return false
	}
	p.busy[key] = true
	slots := p.slots[ws]
	if slots == nil {
		slots = make(chan struct{}, p.share)
		p.slots[ws] = slots
	}
	p.mu.Unlock()
	p.wg.Go(func() {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			p.next(ctx, key, false)
			return
		}
		defer func() { <-slots }()
		for first := true; p.next(ctx, key, first); first = false {
			fn()
		}
	})
	return true
}

// next reports whether key's job runs (again): its first time, or once asked for with rerun,
// and never once ctx ends — a slot and the end can come together; the end wins. When it does
// not run, key stops being busy in the same lock, so a rerun asked for meanwhile is never lost.
func (p *fairPool) next(ctx context.Context, key string, first bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	more := (first || p.again[key]) && ctx.Err() == nil
	delete(p.again, key)
	if !more {
		delete(p.busy, key)
	}
	return more
}

// wait returns once every job started so far has ended.
func (p *fairPool) wait() { p.wg.Wait() }
