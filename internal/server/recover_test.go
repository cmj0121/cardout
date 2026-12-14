package server

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

// panicOnceReader panics on its first Probe and then reads as apptest.Reader does.
type panicOnceReader struct {
	*apptest.Reader
	panicked atomic.Bool
}

func (r *panicOnceReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	if r.panicked.CompareAndSwap(false, true) {
		panic("probe boom")
	}
	return r.Reader.Probe(ctx, src)
}

// TestMergeCheckRecoversPanic: a merge check that panics is logged as one ERR with its stack,
// and the loop runs the next check instead of ending the process.
func TestMergeCheckRecoversPanic(t *testing.T) {
	e := newMCEnv(t, "")
	if _, err := e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "task", Subject: "open"}, apptest.Worker); err != nil {
		t.Fatal(err)
	}
	logs := &apptest.LogBuf{}
	e.mc.logger = zerolog.New(logs)
	e.mc.rd = &panicOnceReader{Reader: e.rd}
	e.mc.tick = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.mc.Run(ctx)
		close(done)
	}()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(5 * time.Second)
	for len(e.rd.Probed()) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("no check after the panic; logs = %s", logs)
		}
		time.Sleep(5 * time.Millisecond)
	}
	l := logs.String()
	if !strings.Contains(l, `"level":"error"`) || !strings.Contains(l, `"goroutine":"merge check"`) ||
		!strings.Contains(l, `"panic":"probe boom"`) || !strings.Contains(l, `"stack":"goroutine `) {
		t.Fatalf("logs = %s", l)
	}
}

type panicSettle struct {
	store.Store
	calls atomic.Int32
}

func (p *panicSettle) SettleWorkspaces(ctx context.Context) ([]core.WorkspacePlan, error) {
	if p.calls.Add(1) == 1 {
		panic("settle boom")
	}
	return nil, nil
}

// TestSettleLoopRecoversPanic: a tick that panics is logged and the next tick still settles.
func TestSettleLoopRecoversPanic(t *testing.T) {
	old := settleTick
	settleTick = time.Millisecond
	t.Cleanup(func() { settleTick = old })
	st := &panicSettle{}
	logs := &apptest.LogBuf{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { settleLoop(ctx, st, zerolog.New(logs)); close(done) }()
	apptest.WaitLog(t, logs, `"goroutine":"settle workspaces"`)
	deadline := time.Now().Add(5 * time.Second)
	for st.calls.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("the loop stopped after the panic")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if l := logs.String(); !strings.Contains(l, `"panic":"settle boom"`) || !strings.Contains(l, `"stack":`) {
		t.Fatalf("logs = %s", l)
	}
}
