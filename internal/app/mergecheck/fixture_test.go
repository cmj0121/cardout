package mergecheck

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// mcEnv is a Checker over a store whose clock and the checker's are the same settable time.
type mcEnv struct {
	mu  sync.Mutex
	at  time.Time
	st  store.Store
	rd  *apptest.Reader
	mc  *Checker
	ctx context.Context

	held map[string]core.Actor // card key -> worker carrying its pick token
}

func newMCEnv(t *testing.T, rules string) *mcEnv {
	t.Helper()
	e := &mcEnv{at: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), rd: apptest.NewReader(), ctx: context.Background(), held: map[string]core.Actor{}}
	st := apptest.OpenStoreAt(t, filepath.Join(t.TempDir(), "cardout.db"), sqlstore.WithClock(e.now))
	e.st = published(st)
	e.mc = New(e.st, e.rd, repocreds.New(e.st, nil, nil), zerolog.Nop())
	e.mc.now = e.now
	if rules != "" {
		e.rd.SetFile(apptest.RepoURL, rules)
	}
	if _, err := e.st.CreateRepo(e.ctx, core.NewRepo{URL: apptest.RepoURL}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *mcEnv) now() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.at
}

func (e *mcEnv) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.at = e.at.Add(d)
}

// commit is a commit at e's current time carrying the given trailer values.
func (e *mcEnv) commit(n int, trailers ...string) gitsrc.Commit {
	return gitsrc.Commit{SHA: apptest.SHA(n), Trailers: trailers, At: e.now()}
}

// passed files a task, moves it to verifying with verify base base and passes it.
func (e *mcEnv) passed(t *testing.T, base *string) string {
	t.Helper()
	key := e.verifying(t, base)
	e.pass(t, key)
	return key
}

// verifying files a task and moves it to verifying with verify base base.
func (e *mcEnv) verifying(t *testing.T, base *string) string {
	t.Helper()
	key := e.processing(t, core.NewCard{})
	ctx := e.ctx
	if base != nil {
		ctx = store.WithVerifyBase(ctx, e.repo(t), *base)
	}
	e.toVerifying(t, ctx, key)
	return key
}

// processing files in as a task, queues it and has worker take it to processing.
func (e *mcEnv) processing(t *testing.T, in core.NewCard) string {
	t.Helper()
	in.Repo, in.Type, in.Subject, in.AC = apptest.RepoA, "task", "task", []string{"done"}
	c, err := e.st.CreateCard(e.ctx, in, apptest.Worker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.QueueCard(e.ctx, c.Key, "", apptest.Worker); err != nil {
		t.Fatal(err)
	}
	e.pickToProcessing(t, c.Key)
	return c.Key
}

// toVerifying moves key, which its holder has in processing, to verifying under ctx.
func (e *mcEnv) toVerifying(t *testing.T, ctx context.Context, key string) core.Card {
	t.Helper()
	c, err := e.st.SetStatus(ctx, key, "verifying", "to verifying", e.held[key])
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// pickToProcessing picks key as worker and moves it to processing.
func (e *mcEnv) pickToProcessing(t *testing.T, key string) {
	t.Helper()
	c, err := e.st.PickCard(e.ctx, key, nil, apptest.Worker)
	if err != nil {
		t.Fatal(err)
	}
	by := apptest.Worker
	by.Token = c.PickToken
	e.held[key] = by
	for _, to := range []string{"planning", "processing"} {
		if _, err := e.st.SetStatus(e.ctx, key, to, "to "+to, by); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *mcEnv) pass(t *testing.T, key string) {
	t.Helper()
	if _, err := e.st.PassCard(e.ctx, key, "green", e.held[key]); err != nil {
		t.Fatal(err)
	}
}

func (e *mcEnv) check(t *testing.T) {
	t.Helper()
	if err := e.mc.CheckRepo(e.ctx, apptest.RepoA); err != nil {
		t.Fatalf("CheckRepo: %v", err)
	}
}

func (e *mcEnv) card(t *testing.T, key string) core.Card {
	t.Helper()
	c, err := e.st.GetCard(e.ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e *mcEnv) repo(t *testing.T) core.Repo {
	t.Helper()
	r, err := store.FindRepo(e.ctx, e.st, apptest.RepoA)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// published is st publishing its changes, as the checker's store should.
func published(st store.Store) store.Store {
	return notify.Wrap(st, notify.NewBroker(zerolog.Nop(), notify.DefaultCaps), nil)
}

// checkAll starts a check of every due repository, as one tick does, and waits for them all.
func (m *Checker) checkAll(ctx context.Context) {
	m.dispatchDue(ctx)
	m.Wait()
}

// instEnv is a Checker over a store holding the default workspace and acme, to which
// installation 7 is linked; both register apptest.HookURL, which only that installation reads.
type instEnv struct {
	st     store.Store
	rd     *apptest.InstallReader
	mc     *Checker
	tokens *repocreds.AppTokens
	acme   int64
	repo   map[int64]string // workspace -> its repo of apptest.HookURL
}

func newInstEnv(t *testing.T) *instEnv {
	t.Helper()
	in := apptest.NewInstalled(t)
	e := &instEnv{st: published(in.Store), rd: in.Reader, tokens: repocreds.NewAppTokens(in.App), acme: in.Acme, repo: map[int64]string{}}
	e.mc = New(e.st, e.rd, repocreds.New(e.st, e.tokens, nil), zerolog.Nop())
	for _, ws := range []int64{core.DefaultWorkspace, in.Acme} {
		repo, err := e.st.CreateRepo(context.Background(), core.NewRepo{URL: apptest.HookURL, Workspace: ws})
		if err != nil {
			t.Fatal(err)
		}
		e.repo[ws] = repo.Hash
	}
	e.rd.Push(apptest.HookURL, gitsrc.Commit{SHA: apptest.SHA(1), At: time.Now().Add(-time.Hour)})
	return e
}

func (e *instEnv) status(t *testing.T, key string) string {
	t.Helper()
	c, err := e.st.GetCard(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return c.Status
}
