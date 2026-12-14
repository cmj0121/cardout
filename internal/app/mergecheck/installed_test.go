package mergecheck

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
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

// TestCountsOnlyItsHash: with the same URL in two workspaces, a commit marks only the
// card whose key, with its repository's hash, is in the trailer.
func TestCountsOnlyItsHash(t *testing.T) {
	e := newInstEnv(t)
	token := apptest.OwnToken
	ctx := context.Background()
	// the default workspace's copy reads with a token of its own, so polling checks both
	if _, err := e.st.UpdateRepo(ctx, e.repo[core.DefaultWorkspace], core.RepoPatch{SetToken: true, Token: &token}); err != nil {
		t.Fatal(err)
	}
	e.rd.Private = map[string]bool{}
	acmeKey := apptest.PassedIn(t, e.st, e.repo[e.acme])
	defKey := apptest.PassedIn(t, e.st, e.repo[core.DefaultWorkspace])
	e.rd.Push(apptest.HookURL, gitsrc.Commit{SHA: apptest.SHA(2), Trailers: []string{acmeKey}, At: time.Now()})
	e.mc.checkAll(ctx)
	if got := e.status(t, acmeKey); got != "merged" {
		t.Fatalf("acme card = %s, want merged", got)
	}
	if got := e.status(t, defKey); got != "verifying" {
		t.Fatalf("default card = %s; a trailer of another hash must not merge it", got)
	}
}

// blockingReader blocks every Probe of the URLs in slow until release is closed, counting how
// many run at once.
type blockingReader struct {
	*apptest.Reader
	slow    map[string]bool
	release chan struct{}
	running atomic.Int32
	peak    atomic.Int32
}

func (b *blockingReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	if b.slow[src.URL] {
		n := b.running.Add(1)
		defer b.running.Add(-1)
		for {
			p := b.peak.Load()
			if n <= p || b.peak.CompareAndSwap(p, n) {
				break
			}
		}
		select {
		case <-b.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return b.Reader.Probe(ctx, src)
}

// TestWorkerShareKeepsWorkspacesApart: while every check of a workspace with many slow
// repositories hangs, at most its share run at once, and another workspace's check still runs
// and merges its card.
func TestWorkerShareKeepsWorkspacesApart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	raw := apptest.OpenStoreAt(t, path)
	apptest.ExecAt(t, path, "INSERT INTO workspaces (slug, name, created_at) VALUES ('busy', 'Busy', 't')")
	busy, err := raw.WorkspaceID(ctx, "busy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.AssignPlan(ctx, "busy", "unlimited"); err != nil {
		t.Fatal(err)
	}
	st := published(raw)
	rd := &blockingReader{Reader: apptest.NewReader(), slow: map[string]bool{}, release: make(chan struct{})}
	const share = 3
	mc := New(st, rd, repocreds.New(st, nil, nil), zerolog.Nop(), WithShare(share))
	for i := range 10 {
		u := "https://github.com/busy/r" + strconv.Itoa(i)
		repo, err := st.CreateRepo(ctx, core.NewRepo{URL: u, Workspace: busy})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateCard(ctx, core.NewCard{Repo: repo.Hash, Type: "task", Subject: "open"}, apptest.Worker); err != nil {
			t.Fatal(err)
		}
		rd.slow[u] = true
	}
	const calm = "https://github.com/calm/repo"
	repo, err := st.CreateRepo(ctx, core.NewRepo{URL: calm})
	if err != nil {
		t.Fatal(err)
	}
	rd.Push(calm, gitsrc.Commit{SHA: apptest.SHA(1), At: time.Now().Add(-time.Hour)})
	key := apptest.PassedIn(t, st, repo.Hash)
	rd.Push(calm, gitsrc.Commit{SHA: apptest.SHA(2), Trailers: []string{key}, At: time.Now()})

	loop, stop := context.WithCancel(ctx)
	defer stop()
	mc.dispatchDue(loop)
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, err := st.GetCard(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if c.Status == "merged" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("calm card = %s while busy's checks hang; want merged", c.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := rd.running.Load(); got != share {
		t.Fatalf("busy checks running = %d, want its share %d", got, share)
	}
	// a second tick while they hang queues none of them again
	mc.dispatchDue(loop)
	close(rd.release)
	mc.Wait()
	if got := rd.peak.Load(); got != share {
		t.Fatalf("busy checks at once = %d, want at most %d", got, share)
	}
}

// TestRateLimitPausesOnlyItsInstallation: a rate limit on an installation's token pauses the
// reads of its repositories until it ends, without calling GitHub, while a repository reading
// with another token goes on.
func TestRateLimitPausesOnlyItsInstallation(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	token := apptest.OwnToken
	def := e.repo[core.DefaultWorkspace]
	if _, err := e.st.UpdateRepo(ctx, def, core.RepoPatch{SetToken: true, Token: &token}); err != nil {
		t.Fatal(err)
	}
	e.rd.Private = map[string]bool{}
	acme := e.repo[e.acme]
	actx := store.InWorkspace(ctx, e.acme)
	until := time.Now().Add(time.Hour)
	e.rd.SetErr(apptest.HookURL, &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited, Until: until})
	if err := e.mc.CheckRepo(actx, acme); err != nil {
		t.Fatal(err)
	}
	if got := e.tokens.PausedUntil(7); !got.Equal(until) {
		t.Fatalf("installation 7 paused until %v, want %v", got, until)
	}
	e.rd.SetErr(apptest.HookURL, nil)
	before := len(e.rd.Probed())
	if err := e.mc.CheckRepo(actx, acme); err != nil {
		t.Fatal(err)
	}
	r, err := store.FindRepo(actx, e.st, acme)
	if err != nil || r.ReadStatus != core.ReadUnreadable || r.LastReadError == nil || !strings.Contains(*r.LastReadError, gitsrc.ReasonRateLimited) {
		t.Fatalf("paused repo = %s %v, %v", r.ReadStatus, r.LastReadError, err)
	}
	if got := len(e.rd.Probed()); got != before {
		t.Fatalf("probes while paused = %d, want %d", got, before)
	}
	// the repository of another credential reads on
	if err := e.mc.CheckRepo(ctx, def); err != nil {
		t.Fatal(err)
	}
	if got := len(e.rd.Probed()); got != before+1 {
		t.Fatalf("probes of the other repo = %d, want %d", got, before+1)
	}
}

// authReader refuses, with auth, every read with a token in refused.
type authReader struct {
	*apptest.Reader
	refused map[string]bool
}

func (r authReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	if r.refused[src.Token] {
		return "", &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	return r.Reader.Probe(ctx, src)
}

// A repository reading with a borrowed sign-in: GitHub's 401 on a token not yet due renews it and
// the read goes on; once the refresh token is refused the repository is unreadable with auth.
func TestRepoReadRenewsRefusedLoginToken(t *testing.T) {
	ctx := context.Background()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db", sqlstore.WithSecret(box))
	account := apptest.Expiring(time.Hour)
	account.UserID, account.Login = 583231, "octocat"
	if _, err := st.SignIn(ctx, account, time.Hour); err != nil {
		t.Fatal(err)
	}
	gh := apptest.NewRefresh(t)
	accounts := repocreds.NewAccountTokens(st, gh.Exchange, zerolog.Nop(), nil)
	login := "octocat"
	repo, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj/a", TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}
	rd := authReader{Reader: apptest.NewReader(), refused: map[string]bool{"ghu_0": true}}
	mc := New(st, rd, repocreds.New(st, nil, accounts), zerolog.Nop())
	r, ok, err := mc.Refresh(ctx, repo.Hash)
	if err != nil || !ok || r.ReadStatus != core.ReadOK {
		t.Fatalf("refresh = %s, %v, %v; want readable after renewal", r.ReadStatus, ok, err)
	}
	if probes := rd.Probed(); len(probes) != 1 || probes[0].Token != "ghu_1" {
		t.Fatalf("probes = %+v, want one with ghu_1", probes)
	}
	if gh.Count() != 1 {
		t.Fatalf("GitHub refresh calls = %d, want 1", gh.Count())
	}

	rd.refused["ghu_1"] = true
	gh.Mu.Lock()
	gh.N = 99 // ghr_1 is no longer live
	gh.Mu.Unlock()
	r, ok, _ = mc.Refresh(ctx, repo.Hash)
	if ok || r.ReadStatus != core.ReadUnreadable || r.LastReadError == nil || !strings.Contains(*r.LastReadError, gitsrc.ReasonAuth) {
		t.Fatalf("refresh with a refused refresh token = %s %v, want unreadable with auth", r.ReadStatus, r.LastReadError)
	}
}

// TestChecksEveryWorkspace: the scheduled check reaches the repositories of every workspace.
func TestChecksEveryWorkspace(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	raw := apptest.OpenStoreAt(t, path)
	apptest.ExecAt(t, path, "INSERT INTO workspaces (slug, name, plan, created_at) VALUES ('acme', 'Acme', 'unlimited', 't')")
	acme, err := raw.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	st := published(raw)
	rd := apptest.NewReader()
	mc := New(st, rd, repocreds.New(st, nil, nil), zerolog.Nop())
	// the same repository, registered in each workspace
	const url = "https://github.com/octo/issues"
	rd.Push(url, gitsrc.Commit{SHA: apptest.SHA(1), At: time.Now().Add(-time.Hour)})
	var keys []string
	for i, ws := range []int64{core.DefaultWorkspace, acme} {
		repo, err := st.CreateRepo(ctx, core.NewRepo{URL: url, Workspace: ws})
		if err != nil {
			t.Fatal(err)
		}
		key := apptest.PassedIn(t, st, repo.Hash)
		rd.Push(url, gitsrc.Commit{SHA: apptest.SHA(2 + i), Trailers: []string{key}, At: time.Now()})
		keys = append(keys, key)
	}
	mc.checkAll(ctx)
	for _, key := range keys {
		c, err := st.GetCard(ctx, key)
		if err != nil || c.Status != "merged" {
			t.Fatalf("%s after the merge check = %s, %v; want merged", key, c.Status, err)
		}
	}
}
