package mergecheck

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// closedEnv is an mcEnv that records every remote read, log line and
// read result.
type closedEnv struct {
	*mcEnv
	path    string
	reads   *apptest.CountingReader
	logs    *apptest.LogBuf
	results []string
}

func newClosedEnv(t *testing.T) *closedEnv {
	t.Helper()
	e := &closedEnv{path: filepath.Join(t.TempDir(), "cardout.db"), logs: &apptest.LogBuf{}}
	e.mcEnv = &mcEnv{at: time.Now().UTC(), rd: apptest.NewReader(), ctx: context.Background(), held: map[string]core.Actor{}}
	e.reads = &apptest.CountingReader{Reader: e.rd}
	e.st = published(apptest.OpenStoreAt(t, e.path))
	e.mc = New(e.st, e.reads, repocreds.New(e.st, nil, nil), zerolog.New(e.logs),
		WithCounter(func(result string) { e.results = append(e.results, result) }))
	if _, err := e.st.CreateRepo(e.ctx, core.NewRepo{URL: apptest.RepoURL}); err != nil {
		t.Fatal(err)
	}
	return e
}

// unread fails when anything reached the remote, was recorded as a read, counted or logged.
func (e *closedEnv) unread(t *testing.T) {
	t.Helper()
	if n := e.reads.Reads.Load(); n != 0 {
		t.Errorf("remote reads = %d, want 0", n)
	}
	if r := e.repo(t); r.ReadStatus != core.ReadUnknown || r.LastReadAt != nil || r.LastReadError != nil {
		t.Errorf("recorded read = %s at %v: %v", r.ReadStatus, r.LastReadAt, r.LastReadError)
	}
	if len(e.results) != 0 {
		t.Errorf("counted %v, want no read", e.results)
	}
	if got := e.logs.String(); got != "" {
		t.Errorf("logged %s", got)
	}
}

func eachClosed(t *testing.T, fn func(t *testing.T, state string)) {
	for _, state := range []string{core.ReviewPending, core.ReviewRejected} {
		t.Run(state, func(t *testing.T) { fn(t, state) })
	}
}

// TestClosedRepoIsNotRead: no refresh, background read, triggered or scheduled check reads a
// repository no admin approved, however many ticks pass, and none records or logs a failure; once
// it is approved, the next tick reads it.
func TestClosedRepoIsNotRead(t *testing.T) {
	eachClosed(t, func(t *testing.T, state string) {
		e := newClosedEnv(t)
		base := apptest.SHA(1)
		key := e.passed(t, &base)
		e.rd.Push(apptest.RepoURL, e.commit(1))
		e.rd.Push(apptest.RepoURL, e.commit(2, key))
		apptest.Review(t, e.path, apptest.RepoA, state)

		if _, ok, err := e.mc.Refresh(e.ctx, apptest.RepoA); ok || core.CodeOf(err) != core.NotApproved {
			t.Fatalf("Refresh = %v, %v, want not_approved", ok, err)
		}
		if r, err := e.mc.ReadNow(e.ctx, e.repo(t)); err != nil || r.Hash != apptest.RepoA || r.Review != state {
			t.Fatalf("ReadNow = %+v, %v, want the repository as it is", r, err)
		}
		for range 3 {
			e.mc.checkAll(e.ctx)
			e.advance(24 * time.Hour)
		}
		e.mc.Trigger(core.DefaultWorkspace, apptest.RepoA)
		e.mc.ReadLater(apptest.RepoA)
		e.mc.bg.Wait()
		e.mc.Wait()
		e.unread(t)

		apptest.Review(t, e.path, apptest.RepoA, core.ReviewApproved)
		e.mc.checkAll(e.ctx)
		if c := e.card(t, key); c.Status != "merged" || e.repo(t).ReadStatus != core.ReadOK {
			t.Fatalf("after the approval: card %s, repository %s", c.Status, e.repo(t).ReadStatus)
		}
	})
}

// TestClosedRepoCards: a held card of a closed repository still moves to verifying, without a
// verify base, and a base still closes, blocking its stack, neither reading the remote.
func TestClosedRepoCards(t *testing.T) {
	eachClosed(t, func(t *testing.T, state string) {
		e := newClosedEnv(t)
		start := apptest.SHA(1)
		base, top, moved := e.passed(t, &start), e.passed(t, &start), e.processing(t, core.NewCard{})
		apptest.ExecAt(t, e.path, "UPDATE repos SET cursor_sha = ? WHERE hash = ?", start, apptest.RepoA) // not taken either
		if _, err := e.st.StackCard(e.ctx, top, &base, e.held[top]); err != nil {
			t.Fatal(err)
		}
		e.rd.Push(apptest.RepoURL, e.commit(1))
		e.rd.Push(apptest.RepoURL, e.commit(2, base))
		apptest.Review(t, e.path, apptest.RepoA, state)

		if c := e.toVerifying(t, e.mc.ReadBase(e.ctx, moved, "processing"), moved); c.Status != "verifying" || c.VerifyBase != nil {
			t.Errorf("moved = %s, base %v", c.Status, c.VerifyBase)
		}
		if _, ok, err := e.mc.CloseLanded(e.ctx, base, "landed", core.Actor{Kind: "human", Name: "local"}); ok || err != nil {
			t.Errorf("CloseLanded = %v, %v of an unread repository", ok, err)
		}
		closed, err := e.mc.CloseCard(e.ctx, base, "dropped", core.Actor{Kind: "human", Name: "local"})
		if err != nil || !slices.Equal(closed.StackedBlocked, []string{top}) {
			t.Errorf("CloseCard blocked %v, %v", closed.StackedBlocked, err)
		}
		e.unread(t)
	})
}

// TestRereadLoginSkipsClosed: a new sign-in re-reads the approved repositories borrowing it only.
func TestRereadLoginSkipsClosed(t *testing.T) {
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st := apptest.OpenStoreAt(t, filepath.Join(t.TempDir(), "cardout.db"), sqlstore.WithSecret(box))
	if _, err := st.SignIn(ctx, core.GitHubAccount{UserID: 583231, Login: "octocat", Token: apptest.AccessToken}, time.Hour); err != nil {
		t.Fatal(err)
	}
	login := "octocat"
	for url, pending := range map[string]bool{"https://github.com/octo/open": false, "https://github.com/octo/closed": true} {
		if _, err := st.CreateRepo(ctx, core.NewRepo{URL: url, TokenLogin: &login, Pending: pending}); err != nil {
			t.Fatal(err)
		}
	}
	rd := apptest.NewReader()
	mc := New(st, rd, repocreds.New(st, nil, nil), zerolog.Nop())
	mc.RereadLogin(ctx, login)
	mc.Drain()
	if p := rd.Probed(); len(p) != 1 || p[0].URL != "https://github.com/octo/open" {
		t.Fatalf("re-read %+v, want the approved repository alone", p)
	}
}

// hostStore answers the git host check of a Refresh with check.
type hostStore struct {
	store.Store
	check func() error
}

func (s hostStore) CheckGitHost(context.Context, string, string) error { return s.check() }

// TestClosedWhileRefreshing: a repository closed between Refresh's check and its token, as by a
// workspace import replacing it, is neither read nor recorded as unreadable; nor is a closed one
// whose host is not allowed.
func TestClosedWhileRefreshing(t *testing.T) {
	e := newClosedEnv(t)
	apptest.ExecAt(t, e.path, "INSERT INTO workspaces (id, slug, name, created_at) VALUES (2, 'acme', 'acme', '2026-01-01T00:00:00Z')")
	apptest.ExecAt(t, e.path, "UPDATE repos SET workspace_id = 2")
	for _, check := range []func() error{
		func() error { apptest.Review(t, e.path, apptest.RepoA, core.ReviewPending); return nil },
		func() error { return core.Errorf(core.Invalid, "the host is not allowed") },
	} {
		e.mc.st = hostStore{Store: e.st, check: check}
		if _, _, err := e.mc.Refresh(e.ctx, apptest.RepoA); core.CodeOf(err) != core.NotApproved {
			t.Fatalf("Refresh = %v, want not_approved", err)
		}
		e.unread(t)
	}
}

// swapReader replaces the repository while its nth read is under way, once.
type swapReader struct {
	*apptest.CountingReader
	nth  int64
	swap func()
	once sync.Once
}

func (r *swapReader) swapped() {
	if r.Reads.Load() == r.nth {
		r.once.Do(r.swap)
	}
}

func (r *swapReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	defer r.swapped()
	return r.CountingReader.Probe(ctx, src)
}

func (r *swapReader) Head(ctx context.Context, src gitsrc.Source, branch string) (string, error) {
	defer r.swapped()
	return r.CountingReader.Head(ctx, src, branch)
}

func (r *swapReader) ReadFile(ctx context.Context, src gitsrc.Source, branch, path string) ([]byte, error) {
	defer r.swapped()
	return r.CountingReader.ReadFile(ctx, src, branch, path)
}

func (r *swapReader) Range(ctx context.Context, src gitsrc.Source, base, branch, key string) ([]gitsrc.Commit, error) {
	defer r.swapped()
	return r.CountingReader.Range(ctx, src, base, branch, key)
}

func (r *swapReader) Commits(ctx context.Context, src gitsrc.Source, branch, key string, since time.Time, cur gitsrc.Cursor) ([]gitsrc.Commit, gitsrc.Cursor, error) {
	defer r.swapped()
	return r.CountingReader.Commits(ctx, src, branch, key, since, cur)
}

// eachSwap runs fn with a swap that gives the repository another URL, closing it or not, while the
// nth read of it is under way.
func eachSwap(t *testing.T, reads int64, fn func(t *testing.T, e *closedEnv, arm func())) {
	for _, state := range []string{core.ReviewPending, core.ReviewApproved} {
		for nth := int64(1); nth <= reads; nth++ {
			t.Run(fmt.Sprintf("%s at read %d", state, nth), func(t *testing.T) {
				e := newClosedEnv(t)
				fn(t, e, func() {
					e.mc.rd = &swapReader{CountingReader: e.reads, nth: nth, swap: func() {
						apptest.ExecAt(t, e.path, "DELETE FROM repo_rules WHERE repo = ?", apptest.RepoA)
						apptest.ExecAt(t, e.path, "UPDATE repos SET url = 'https://github.com/octo/other', review = ? WHERE hash = ?", state, apptest.RepoA)
					}}
				})
			})
		}
	}
}

// unrecorded fails when the swapped repository took anything from the read of the one before it.
func (e *closedEnv) unrecorded(t *testing.T) {
	t.Helper()
	if r := e.repo(t); r.ReadStatus != core.ReadUnknown || r.LastReadAt != nil || r.RulesSource != nil || r.CursorSHA != "" {
		t.Errorf("the replaced repository = %+v, want it unread", r)
	}
	if len(e.results) != 0 || e.logs.String() != "" {
		t.Errorf("counted %v, logged %s", e.results, e.logs.String())
	}
}

// TestRefreshOfReplacedRepo: a repository an import replaces during any read of a Refresh takes
// neither the rules, the status nor the merges read from the one before it.
func TestRefreshOfReplacedRepo(t *testing.T) {
	// the reads: Probe, ReadFile, Range
	eachSwap(t, 3, func(t *testing.T, e *closedEnv, arm func()) {
		base := apptest.SHA(1)
		key := e.passed(t, &base)
		e.rd.SetFile(apptest.RepoURL, "version: 1\nverify:\n  - old\n")
		e.rd.Push(apptest.RepoURL, e.commit(1))
		e.rd.Push(apptest.RepoURL, e.commit(2, key))
		arm()
		e.mc.check(e.ctx, apptest.RepoA)
		if n := e.reads.Reads.Load(); n == 0 {
			t.Error("nothing was read, so nothing was swapped")
		}
		if c := e.card(t, key); c.Status != "verifying" || c.MergeChecks != 0 {
			t.Errorf("card = %s after %d checks, want it untouched", c.Status, c.MergeChecks)
		}
		e.unrecorded(t)
	})
}

// TestBaseReadsOfReplacedRepo: a card takes no verify base, and no landing, from the repository an
// import replaced during the read; its close then blocks the cards stacked on it.
func TestBaseReadsOfReplacedRepo(t *testing.T) {
	eachSwap(t, 1, func(t *testing.T, e *closedEnv, arm func()) {
		card := e.processing(t, core.NewCard{})
		e.rd.Push(apptest.RepoURL, e.commit(1))
		arm()
		ctx := e.mc.ReadBase(e.ctx, card, "processing")
		if n := e.reads.Reads.Load(); n != 1 {
			t.Errorf("%d reads, so nothing was swapped", n)
		}
		if c := e.toVerifying(t, ctx, card); c.Status != "verifying" || c.VerifyBase != nil {
			t.Errorf("card = %s, base %v; want verifying without one", c.Status, c.VerifyBase)
		}
		e.unrecorded(t)
	})
	eachSwap(t, 1, func(t *testing.T, e *closedEnv, arm func()) {
		start := apptest.SHA(1)
		base, top := e.passed(t, &start), e.passed(t, &start)
		if _, err := e.st.StackCard(e.ctx, top, &base, e.held[top]); err != nil {
			t.Fatal(err)
		}
		e.rd.Push(apptest.RepoURL, e.commit(2, base))
		arm()
		closed, err := e.mc.CloseCard(e.ctx, base, "dropped", core.Actor{Kind: "human", Name: "local"})
		if err != nil || closed.Status != "closed" || !slices.Equal(closed.StackedBlocked, []string{top}) {
			t.Errorf("CloseCard = %s, blocked %v, %v", closed.Status, closed.StackedBlocked, err)
		}
		e.unrecorded(t)
	})
}
