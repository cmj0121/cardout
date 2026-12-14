package settle

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// TestLoop: the background settling turns a workspace whose grace has ended read
// only, and logs it.
func TestLoop(t *testing.T) {
	path := t.TempDir() + "/cardout.db"
	st := apptest.OpenStoreAt(t, path)
	bg := context.Background()
	if _, err := st.CreateRepo(bg, core.NewRepo{URL: "https://example.invalid/o/one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetPlan(bg, core.Plan{Name: "none", MaxRepos: new(0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AssignPlan(bg, "", "none"); err != nil {
		t.Fatal(err)
	}
	apptest.ExecAt(t, path, "UPDATE workspaces SET grace_until = '2000-01-01T00:00:00.000Z' WHERE id = 1")

	old := tick
	tick = time.Millisecond
	t.Cleanup(func() { tick = old })
	logs := &apptest.LogBuf{}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { Loop(ctx, st, zerolog.New(logs)); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logs.String(), "workspace state changed") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if l := logs.String(); !strings.Contains(l, `"state":"read_only"`) || !strings.Contains(l, `"workspace":"default"`) {
		t.Fatalf("logs = %s", l)
	}
	if wp, err := st.WorkspacePlan(bg, core.DefaultWorkspace); err != nil || wp.State != core.StateReadOnly {
		t.Fatalf("plan = %+v, %v", wp, err)
	}

	// a failure is logged
	logs = &apptest.LogBuf{}
	Once(bg, brokenSettle{st}, zerolog.New(logs))
	if !strings.Contains(logs.String(), "settle workspaces") {
		t.Fatalf("logs = %s", logs)
	}
}

type brokenSettle struct{ store.Store }

func (brokenSettle) SettleWorkspaces(context.Context) ([]core.WorkspacePlan, error) {
	return nil, errors.New("boom")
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

// TestLoopRecoversPanic: a tick that panics is logged and the next tick still settles.
func TestLoopRecoversPanic(t *testing.T) {
	old := tick
	tick = time.Millisecond
	t.Cleanup(func() { tick = old })
	st := &panicSettle{}
	logs := &apptest.LogBuf{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { Loop(ctx, st, zerolog.New(logs)); close(done) }()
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
