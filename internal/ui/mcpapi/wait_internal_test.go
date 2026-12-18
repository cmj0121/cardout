package mcpapi

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// fastWait makes card_wait re-read the store every millisecond for the test, changes or not.
func fastWait(t *testing.T) {
	t.Helper()
	waitEvery(t, time.Millisecond, time.Millisecond)
}

// waitEvery sets card_wait's minimum interval and fallback tick for the test.
func waitEvery(t *testing.T, minInterval, fallback time.Duration) {
	t.Helper()
	oldMin, oldFallback := waitMinInterval, waitFallback
	waitMinInterval, waitFallback = minInterval, fallback
	t.Cleanup(func() { waitMinInterval, waitFallback = oldMin, oldFallback })
}

// liveTokens is a store to which every agent token is live.
type liveTokens struct{ store.Store }

func (liveTokens) AgentTokenLive(context.Context, int64) error { return nil }

// TestMCPCardWaitCapsPerTokenAndWorkspace: one agent token holds at most maxTokenWaiters card_wait
// calls and one workspace at most maxWorkspaceWaiters, so neither takes every server-wide slot.
func TestMCPCardWaitCapsPerTokenAndWorkspace(t *testing.T) {
	fastWait(t)
	m := &mcpTools{st: liveTokens{apptest.OpenStore(t)}, wake: notify.NewBroker(zerolog.Nop(), notify.DefaultCaps), drain: &reqctx.Drain{}, waiters: new(atomic.Int64)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	as := func(ws, token int64) context.Context {
		return store.InWorkspace(reqctx.WithToken(ctx, &core.TokenAuth{AgentToken: core.AgentToken{ID: token, Workspace: ws}}), ws)
	}
	var held int64
	hold := func(ws, token int64, n int) {
		t.Helper()
		for range n {
			go func() { _, _ = m.wait(as(ws, token), cardWaitIn{TimeoutSeconds: maxWaitSeconds}) }()
		}
		held += int64(n)
		for end := time.Now().Add(5 * time.Second); m.waiters.Load() != held; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("waiters = %d, want %d", m.waiters.Load(), held)
			}
		}
	}
	busy := func(ws, token int64) {
		t.Helper()
		if _, err := m.wait(as(ws, token), cardWaitIn{TimeoutSeconds: 1}); core.CodeOf(err) != core.Busy {
			t.Fatalf("card_wait by token %d in workspace %d = %v, want busy", token, ws, err)
		}
	}
	if maxTokenWaiters >= maxWorkspaceWaiters || maxWorkspaceWaiters >= maxWaiters {
		t.Fatalf("caps %d/%d/%d do not narrow", maxTokenWaiters, maxWorkspaceWaiters, maxWaiters)
	}

	hold(1, 1, int(maxTokenWaiters))
	busy(1, 1)
	hold(1, 2, int(maxWorkspaceWaiters-maxTokenWaiters))
	busy(1, 3)
	hold(2, 4, 1)
	cancel()
	for end := time.Now().Add(5 * time.Second); m.waiters.Load() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waiters after cancel = %d", m.waiters.Load())
		}
	}
	m.slots.mu.Lock()
	defer m.slots.mu.Unlock()
	if len(m.slots.workspace) != 0 || len(m.slots.token) != 0 {
		t.Fatalf("slots after cancel = %v %v", m.slots.workspace, m.slots.token)
	}
}

// TestMCPCardWaitTokenlessHoldsEverySlot: calls without an agent token (local mode, the static
// bearer) all land in the default workspace and count only against the server-wide maxWaiters.
func TestMCPCardWaitTokenlessHoldsEverySlot(t *testing.T) {
	fastWait(t)
	m := &mcpTools{st: apptest.OpenStore(t), wake: notify.NewBroker(zerolog.Nop(), notify.DefaultCaps), drain: &reqctx.Drain{}, waiters: new(atomic.Int64)}
	ctx, cancel := context.WithCancel(store.InWorkspace(context.Background(), core.DefaultWorkspace))
	defer cancel()
	for range maxWaiters {
		go func() { _, _ = m.wait(ctx, cardWaitIn{TimeoutSeconds: maxWaitSeconds}) }()
	}
	for end := time.Now().Add(5 * time.Second); m.waiters.Load() != maxWaiters; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waiters = %d, want %d", m.waiters.Load(), maxWaiters)
		}
	}
	if _, err := m.wait(ctx, cardWaitIn{TimeoutSeconds: 1}); core.CodeOf(err) != core.Busy {
		t.Fatalf("card_wait past maxWaiters = %v, want busy", err)
	}
	cancel()
	for end := time.Now().Add(5 * time.Second); m.waiters.Load() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waiters after cancel = %d", m.waiters.Load())
		}
	}
}

// waitStore answers card_wait's reads from memory and counts them: RepoA with no card, or with
// one ready task once ready is set.
type waitStore struct {
	store.Store
	reads atomic.Int64
	ready atomic.Bool
	dead  atomic.Bool // its agent tokens no longer authenticate
	// closed makes RepoA one that is not approved
	closed atomic.Bool
}

func (s *waitStore) AgentTokenLive(context.Context, int64) error {
	if s.dead.Load() {
		return &core.Error{Code: core.NotFound, Message: "gone"}
	}
	return nil
}

func (s *waitStore) ListRepos(context.Context) ([]core.Repo, error) {
	return []core.Repo{{Hash: apptest.RepoA}}, nil
}

func (s *waitStore) ListCards(_ context.Context, f core.CardFilter) ([]core.Card, error) {
	s.reads.Add(1)
	if f.Approved && s.closed.Load() {
		return nil, core.CheckReview(f.Repo, core.ReviewPending)
	}
	if !s.ready.Load() {
		return nil, nil
	}
	return []core.Card{{Key: apptest.KeyA(1), Repo: apptest.RepoA, Type: "task", Status: "queued"}}, nil
}

// countedWaker is a broker that counts its open wakes and every one opened.
type countedWaker struct {
	*notify.Broker
	open, opened atomic.Int64
}

func (w *countedWaker) Wake(workspace int64) (<-chan struct{}, func()) {
	ch, cancel := w.Broker.Wake(workspace)
	w.open.Add(1)
	w.opened.Add(1)
	return ch, func() {
		cancel()
		w.open.Add(-1)
	}
}

// waitEnv is a card_wait over a waitStore, woken through b, called in workspace 1.
type waitEnv struct {
	m   *mcpTools
	st  *waitStore
	b   *countedWaker
	ctx context.Context
}

func newWaitEnv(t *testing.T) *waitEnv {
	t.Helper()
	st := &waitStore{}
	b := &countedWaker{Broker: notify.NewBroker(zerolog.Nop(), notify.DefaultCaps)}
	ctx, cancel := context.WithCancel(store.InWorkspace(context.Background(), 1))
	t.Cleanup(cancel)
	return &waitEnv{&mcpTools{st: st, wake: b, drain: &reqctx.Drain{}, waiters: new(atomic.Int64)}, st, b, ctx}
}

type waitResult struct {
	out cardListOut
	err error
}

// start calls card_wait for any queuer in ctx and returns where its answer arrives, once it
// has read the store n times.
func (e *waitEnv) start(t *testing.T, ctx context.Context, seconds int, n int64) <-chan waitResult {
	t.Helper()
	done := make(chan waitResult, 1)
	go func() {
		out, err := e.m.wait(ctx, cardWaitIn{QueuedBy: "any", TimeoutSeconds: seconds})
		done <- waitResult{out, err}
	}()
	for end := time.Now().Add(10 * time.Second); e.st.reads.Load() < n; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("store read %d times, want %d", e.st.reads.Load(), n)
		}
	}
	return done
}

// answer is the keys card_wait answered with on done, within ten seconds.
func answer(t *testing.T, done <-chan waitResult) ([]string, error) {
	t.Helper()
	select {
	case r := <-done:
		keys := []string{}
		for _, c := range r.out.Cards {
			keys = append(keys, c.Key)
		}
		return keys, r.err
	case <-time.After(10 * time.Second):
		t.Fatal("card_wait did not return")
		return nil, nil
	}
}

func cardChange(workspace int64) notify.Change {
	return notify.Change{Repo: apptest.RepoA, Kind: "cards", Workspace: workspace}
}

// TestCardWaitWakesOnChange: a card change in the waiter's workspace makes it read the store at
// once, long before the fallback tick, while another workspace's or another kind's does not.
func TestCardWaitWakesOnChange(t *testing.T) {
	waitEvery(t, time.Millisecond, time.Hour)
	e := newWaitEnv(t)
	done := e.start(t, e.ctx, maxWaitSeconds, 1)

	for range 100 {
		e.b.Publish(cardChange(2))
		e.b.Publish(notify.Change{Repo: apptest.RepoA, Kind: "runs", Workspace: 1})
	}
	time.Sleep(50 * time.Millisecond) // long enough for a waiter wrongly woken to read again
	if n := e.st.reads.Load(); n != 1 {
		t.Fatalf("store read %d times after changes that are not this workspace's cards, want 1", n)
	}

	e.st.ready.Store(true)
	e.b.Publish(cardChange(1))
	if keys, err := answer(t, done); err != nil || len(keys) != 1 || keys[0] != apptest.KeyA(1) {
		t.Fatalf("card_wait after a change = %v, %v; want %s", keys, err, apptest.KeyA(1))
	}
	if n := e.st.reads.Load(); n != 2 {
		t.Fatalf("store read %d times, want 2", n)
	}
}

// TestCardWaitClosedRepo: a repository that is not approved neither ends a wait nor makes it read
// the store over and over, and its ready card is found at the next read once it is approved.
func TestCardWaitClosedRepo(t *testing.T) {
	waitEvery(t, time.Millisecond, time.Hour)
	e := newWaitEnv(t)
	e.st.closed.Store(true)
	e.st.ready.Store(true)
	done := e.start(t, e.ctx, maxWaitSeconds, 1)
	time.Sleep(50 * time.Millisecond) // long enough for a waiter in a loop to read again
	if n := e.st.reads.Load(); n != 1 {
		t.Fatalf("store read %d times while the repository is closed, want 1", n)
	}
	e.st.closed.Store(false)
	e.b.Publish(cardChange(1))
	if keys, err := answer(t, done); err != nil || len(keys) != 1 || keys[0] != apptest.KeyA(1) {
		t.Fatalf("card_wait after the approval = %v, %v; want %s", keys, err, apptest.KeyA(1))
	}
}

// TestCardWaitReadsOncePerInterval: however many changes arrive, a waiter reads the store at
// most once per minimum interval, and a change inside an interval is still read at its end.
func TestCardWaitReadsOncePerInterval(t *testing.T) {
	const interval = 20 * time.Millisecond
	waitEvery(t, interval, time.Hour)
	e := newWaitEnv(t)
	began := time.Now()
	done := e.start(t, e.ctx, maxWaitSeconds, 1)
	for burst := time.Now(); time.Since(burst) < 10*interval; {
		e.b.Publish(cardChange(1))
	}
	e.st.ready.Store(true)
	e.b.Publish(cardChange(1)) // read once the interval it falls in ends
	if keys, err := answer(t, done); err != nil || len(keys) != 1 {
		t.Fatalf("card_wait after the burst = %v, %v; want one card", keys, err)
	}
	reads, most := e.st.reads.Load(), 1+int64(time.Since(began)/interval)
	if reads < 2 || reads > most {
		t.Fatalf("store read %d times, want 2..%d", reads, most)
	}
}

// TestCardWaitFallbackTick: with no change published, a waiter still finds a card that became
// ready, on the fallback tick.
func TestCardWaitFallbackTick(t *testing.T) {
	waitEvery(t, time.Millisecond, 5*time.Millisecond)
	e := newWaitEnv(t)
	done := e.start(t, e.ctx, maxWaitSeconds, 1)
	e.st.ready.Store(true)
	if keys, err := answer(t, done); err != nil || len(keys) != 1 {
		t.Fatalf("card_wait on the fallback tick = %v, %v; want one card", keys, err)
	}
}

// TestCardWaitEndsWithoutATick: the timeout, the drain and the server stop answer no cards and a
// cancelled call its error, none waiting for a read; and each call's watch ends with it.
func TestCardWaitEndsWithoutATick(t *testing.T) {
	waitEvery(t, time.Hour, time.Hour)
	e := newWaitEnv(t)
	none := func(what string, done <-chan waitResult) {
		t.Helper()
		if keys, err := answer(t, done); err != nil || keys == nil || len(keys) != 0 {
			t.Fatalf("card_wait on %s = %v, %v; want an empty list", what, keys, err)
		}
	}

	began := time.Now()
	none("timeout", e.start(t, e.ctx, 1, 1))
	if d := time.Since(began); d < time.Second {
		t.Fatalf("card_wait timed out after %v, want 1s", d)
	}

	stop, stopNow := context.WithCancel(context.Background())
	done := e.start(t, reqctx.WithStop(e.ctx, stop), maxWaitSeconds, 2)
	stopNow()
	none("stop", done)

	ctx, cancel := context.WithCancel(context.Background()) // no workspace: every one is watched
	done = e.start(t, ctx, maxWaitSeconds, 3)
	cancel()
	if _, err := answer(t, done); err != context.Canceled {
		t.Fatalf("card_wait cancelled = %v", err)
	}

	done = e.start(t, e.ctx, maxWaitSeconds, 4)
	e.m.drain.Start()
	none("drain", done)
	none("a call while draining", e.start(t, e.ctx, maxWaitSeconds, 4))

	if n := e.st.reads.Load(); n != 4 {
		t.Fatalf("store read %d times, want 4: one per waiting call", n)
	}
	if e.b.opened.Load() != 4 || e.b.open.Load() != 0 || e.m.waiters.Load() != 0 {
		t.Fatalf("wakes opened %d, still open %d, waiters %d; want 4, 0, 0", e.b.opened.Load(), e.b.open.Load(), e.m.waiters.Load())
	}
}

// TestCardWaitReleasesItsWatch: every call ends its watch when it returns, however it returns,
// so the broker holds none after many.
func TestCardWaitReleasesItsWatch(t *testing.T) {
	waitEvery(t, time.Millisecond, time.Hour)
	e := newWaitEnv(t)
	for range 50 {
		done := e.start(t, e.ctx, maxWaitSeconds, 0)
		e.st.ready.Store(true)
		e.b.Publish(cardChange(1))
		if keys, err := answer(t, done); err != nil || len(keys) != 1 {
			t.Fatalf("card_wait = %v, %v; want one card", keys, err)
		}
		e.st.ready.Store(false)
		if _, err := e.m.wait(e.ctx, cardWaitIn{TimeoutSeconds: -1}); core.CodeOf(err) != core.Invalid {
			t.Fatalf("card_wait with a bad timeout = %v", err)
		}
	}
	if e.b.opened.Load() != 50 || e.b.open.Load() != 0 {
		t.Fatalf("wakes opened %d, still open %d; want 50 and 0", e.b.opened.Load(), e.b.open.Load())
	}
}

// TestCardWaitEndsWithItsToken: a user deactivated while their agent token waits wakes the call,
// which ends with not_found and no card, even when one became ready; a call without an agent token
// goes on.
func TestCardWaitEndsWithItsToken(t *testing.T) {
	waitEvery(t, time.Millisecond, time.Hour)
	e := newWaitEnv(t)
	held := e.start(t, reqctx.WithToken(e.ctx, &core.TokenAuth{AgentToken: core.AgentToken{ID: 1, Workspace: 1}}), maxWaitSeconds, 1)
	open := e.start(t, e.ctx, maxWaitSeconds, 2)

	e.st.dead.Store(true)
	e.st.ready.Store(true)
	e.b.Publish(notify.Change{Kind: "members", Workspace: notify.EveryWorkspace})
	if keys, err := answer(t, held); core.CodeOf(err) != core.NotFound || len(keys) != 0 {
		t.Fatalf("card_wait of a dead token = %v, %v; want not_found", keys, err)
	}
	if keys, err := answer(t, open); err != nil || len(keys) != 1 {
		t.Fatalf("card_wait without a token = %v, %v; want one card", keys, err)
	}
}
