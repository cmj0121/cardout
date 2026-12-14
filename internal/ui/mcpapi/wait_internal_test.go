package mcpapi

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// fastWait makes card_wait poll every millisecond for the test.
func fastWait(t *testing.T) {
	t.Helper()
	old := waitPoll
	waitPoll = time.Millisecond
	t.Cleanup(func() { waitPoll = old })
}

// TestMCPCardWaitCapsPerTokenAndWorkspace: one agent token holds at most maxTokenWaiters card_wait
// calls and one workspace at most maxWorkspaceWaiters, so neither takes every server-wide slot.
func TestMCPCardWaitCapsPerTokenAndWorkspace(t *testing.T) {
	fastWait(t)
	m := &mcpTools{st: apptest.OpenStore(t), drain: &reqctx.Drain{}, waiters: new(atomic.Int64)}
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
	m := &mcpTools{st: apptest.OpenStore(t), drain: &reqctx.Drain{}, waiters: new(atomic.Int64)}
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
