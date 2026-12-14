// Package fairpool runs background jobs with a share of workers per workspace, so one workspace's
// many or slow repositories never hold back another's.
package fairpool

import (
	"context"
	"sync"
)

// DefaultShare is how many background jobs of one kind (merge checks, issue syncs) one
// workspace runs at a time when New is given none.
const DefaultShare = 2

// Pool runs background jobs with at most share of them at a time per workspace, so a
// workspace with many or slow repositories holds only its own slots and never another's.
// A job whose key is already queued or running is not queued again; asked for with rerun while
// it is, it runs once more afterwards, so what changed meanwhile is not missed.
type Pool struct {
	share int

	mu    sync.Mutex
	slots map[int64]chan struct{} // workspace id -> its slots in use
	busy  map[string]bool         // keys queued or running
	again map[string]bool         // running keys asked for again
	wg    sync.WaitGroup
}

// New returns a pool running share jobs at a time per workspace; share below 1 is DefaultShare.
func New(share int) *Pool {
	if share < 1 {
		share = DefaultShare
	}
	return &Pool{share: share, slots: map[int64]chan struct{}{}, busy: map[string]bool{}, again: map[string]bool{}}
}

// Run starts fn once workspace ws has a free slot, unless ctx ends first. When key is already
// queued or running it starts nothing and reports false; with rerun, that job runs once more.
func (p *Pool) Run(ctx context.Context, ws int64, key string, rerun bool, fn func()) bool {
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
func (p *Pool) next(ctx context.Context, key string, first bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	more := (first || p.again[key]) && ctx.Err() == nil
	delete(p.again, key)
	if !more {
		delete(p.busy, key)
	}
	return more
}

// Wait returns once every job started so far has ended.
func (p *Pool) Wait() { p.wg.Wait() }
