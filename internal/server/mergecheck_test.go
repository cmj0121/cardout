package server

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

const mcURL = "https://github.com/cmj/cardout"

// mcEnv is a MergeChecker over a store whose clock and the checker's are the same settable time.
type mcEnv struct {
	mu  sync.Mutex
	at  time.Time
	st  store.Store
	rd  *apptest.Reader
	mc  *MergeChecker
	ctx context.Context

	held map[string]core.Actor // card key -> worker carrying its pick token
}

func newMCEnv(t *testing.T, rules string) *mcEnv {
	t.Helper()
	e := &mcEnv{at: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), rd: apptest.NewReader(), ctx: context.Background(), held: map[string]core.Actor{}}
	st := apptest.OpenStoreAt(t, filepath.Join(t.TempDir(), "cardout.db"), sqlstore.WithClock(e.now))
	b := NewBroker(zerolog.Nop())
	e.st = Notifying(st, b)
	e.mc = NewMergeChecker(e.st, e.rd, b, zerolog.Nop())
	e.mc.now = e.now
	if rules != "" {
		e.rd.SetFile(mcURL, rules)
	}
	if _, err := e.st.CreateRepo(e.ctx, core.NewRepo{URL: mcURL}); err != nil {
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
	c, err := e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "task", Subject: "task", AC: []string{"done"}}, apptest.Worker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.QueueCard(e.ctx, c.Key, "", apptest.Worker); err != nil {
		t.Fatal(err)
	}
	e.pickToVerifying(t, c.Key)
	if err := e.st.SetVerifyBase(e.ctx, c.Key, base); err != nil {
		t.Fatal(err)
	}
	return c.Key
}

// pickToVerifying picks key as worker and moves it through to verifying.
func (e *mcEnv) pickToVerifying(t *testing.T, key string) {
	t.Helper()
	c, err := e.st.PickCard(e.ctx, key, nil, apptest.Worker)
	if err != nil {
		t.Fatal(err)
	}
	by := apptest.Worker
	by.Token = c.PickToken
	e.held[key] = by
	for _, to := range []string{"planning", "processing", "verifying"} {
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

func TestMergeCheckIgnoresTrailerBeforeVerifyBase(t *testing.T) {
	e := newMCEnv(t, "")
	key := apptest.KeyA(1)
	e.rd.Push(mcURL, e.commit(1, key)) // an earlier PR of the same card
	base := apptest.SHA(1)
	if got := e.passed(t, &base); got != key {
		t.Fatalf("key = %s", got)
	}
	e.check(t)
	if c := e.card(t, key); c.Status != "verifying" || c.MergeChecks != 1 {
		t.Fatalf("after earlier PR: status %s, checks %d", c.Status, c.MergeChecks)
	}

	e.advance(time.Minute)
	e.rd.Push(mcURL, e.commit(2, key))
	e.advance(15 * time.Minute)
	e.check(t)
	c := e.card(t, key)
	if c.Status != "merged" {
		t.Fatalf("after later PR: status %s", c.Status)
	}
	last := c.Activity[len(c.Activity)-1]
	if last.Kind != "merge" || last.Actor != core.System {
		t.Fatalf("merge event = %+v", last)
	}
	if r := e.repo(t); r.ReadStatus != core.ReadOK {
		t.Fatalf("read status = %s", r.ReadStatus)
	}
}

func TestMergeCheckMergeCommitLanding(t *testing.T) {
	e := newMCEnv(t, "")
	key := apptest.KeyA(1)
	e.rd.Push(mcURL, e.commit(1))
	base := apptest.SHA(1)
	e.passed(t, &base)
	// The PR commit is dated before the base but lands after it through a merge commit.
	pr := gitsrc.Commit{SHA: apptest.SHA(2), Trailers: []string{key}, At: e.now().Add(-time.Hour)}
	e.rd.Push(mcURL, pr)
	e.rd.Push(mcURL, e.commit(3))
	e.check(t)
	if c := e.card(t, key); c.Status != "merged" {
		t.Fatalf("status = %s", c.Status)
	}
}

// TestMergeCheckIssueLinkedCard checks that a card linked to a GitHub issue is merged by its key alone: the
// commit's `Refs: #12` trailer is not the configured trailer, so the reader drops it and the check ignores it.
func TestMergeCheckIssueLinkedCard(t *testing.T) {
	e := newMCEnv(t, "")
	e.rd.Push(mcURL, e.commit(1))
	base := apptest.SHA(1)
	human := core.Actor{Kind: "human", Name: "local"}
	out, err := e.st.ImportIssues(e.ctx, apptest.RepoA, []core.NewIssue{{
		Issue: core.Issue{Number: 12, URL: mcURL + "/issues/12"}, Type: "task", Subject: "linked",
	}}, human)
	if err != nil || len(out.Imported) != 1 {
		t.Fatalf("ImportIssues = %+v, %v", out, err)
	}
	key := out.Imported[0].Key
	if _, err := e.st.UpdateCard(e.ctx, key, core.CardPatch{AC: &[]string{"done"}}, human); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.QueueCard(e.ctx, key, "", human); err != nil {
		t.Fatal(err)
	}
	e.pickToVerifying(t, key)
	if err := e.st.SetVerifyBase(e.ctx, key, &base); err != nil {
		t.Fatal(err)
	}
	e.pass(t, key)
	e.rd.Push(mcURL, e.commit(2, key))
	e.check(t)
	if c := e.card(t, key); c.Status != "merged" || c.Issue == nil || c.Issue.Number != 12 {
		t.Fatalf("card = %s %+v, want merged and still linked to #12", c.Status, c.Issue)
	}
}

func TestMergeCheckNullBaseScansWindow(t *testing.T) {
	e := newMCEnv(t, "")
	key := e.passed(t, nil)
	e.rd.Push(mcURL, e.commit(1, "co-"+strings.ToLower(apptest.RepoA)+"-1"))
	e.check(t)
	if c := e.card(t, key); c.Status != "merged" {
		t.Fatalf("status = %s", c.Status)
	}
	if r := e.repo(t); r.CursorSHA != apptest.SHA(1) {
		t.Fatalf("cursor = %q", r.CursorSHA)
	}

	// A trailer that lands before its card passes, while the cursor moves past it, still counts.
	b := e.passed(t, nil)
	c := e.verifying(t, nil)
	e.rd.Push(mcURL, e.commit(2, c))
	e.check(t)
	if r := e.repo(t); r.CursorSHA != apptest.SHA(2) {
		t.Fatalf("cursor = %q", r.CursorSHA)
	}
	if got := e.card(t, c); got.Status != "verifying" {
		t.Fatalf("unpassed card merged: %s", got.Status)
	}
	e.pass(t, c)
	e.advance(15 * time.Minute)
	e.check(t)
	if got := e.card(t, c); got.Status != "merged" {
		t.Fatalf("card passed after its trailer landed: status %s", got.Status)
	}
	if got := e.card(t, b); got.Status != "verifying" || got.MergeChecks != 2 {
		t.Fatalf("unlanded card: status %s, checks %d", got.Status, got.MergeChecks)
	}
	for i, cur := range e.rd.Scans {
		if cur.SHA != "" {
			t.Fatalf("scan %d read from cursor %q, want the full window", i, cur.SHA)
		}
	}
}

func TestMergeCheckBaseGone(t *testing.T) {
	e := newMCEnv(t, "version: 1\nmerge_check:\n  interval: 1m\n  limit: 2\n")
	e.rd.Push(mcURL, e.commit(1))
	gone, base := "abcdef1"+strings.Repeat("0", 33), apptest.SHA(1)
	lost := e.passed(t, &gone)
	ok := e.passed(t, &base)
	e.rd.Push(mcURL, e.commit(2, ok))
	e.check(t)
	if r := e.repo(t); r.ReadStatus != core.ReadOK {
		t.Fatalf("read status = %s %v", r.ReadStatus, r.LastReadError)
	}
	if c := e.card(t, ok); c.Status != "merged" {
		t.Fatalf("other card: status %s", c.Status)
	}
	c := e.card(t, lost)
	note := "verify base " + gone[:7] + " is no longer on main"
	if last := c.Activity[len(c.Activity)-1]; c.MergeChecks != 1 || !strings.Contains(last.Text, note) {
		t.Fatalf("lost card: checks %d, last event %+v", c.MergeChecks, last)
	}
	e.advance(time.Minute)
	e.check(t)
	c = e.card(t, lost)
	if last := c.Activity[len(c.Activity)-1]; c.Status != "blocked" || !strings.Contains(last.Text, note) {
		t.Fatalf("lost card at the limit: status %s, last event %+v", c.Status, last)
	}
}

// An imported card may carry a verify base shorter than a commit SHA; its note must not panic.
func TestMergeCheckShortBaseGone(t *testing.T) {
	e := newMCEnv(t, "")
	e.rd.Push(mcURL, e.commit(1))
	short := "abc"
	due := []core.Card{{Key: "CO-1", CreatedAt: e.now().Format(time.RFC3339), VerifyBase: &short}}
	sc, _, err := e.mc.landed(e.ctx, gitsrc.Source{URL: mcURL}, "main", "Cardout", due)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sc.Notes["CO-1"], "verify base abc is no longer on main"; got != want {
		t.Fatalf("note = %q, want %q", got, want)
	}
}

func TestMergeCheckLandedMustStillMatch(t *testing.T) {
	e := newMCEnv(t, "")
	base, other := apptest.SHA(1), apptest.SHA(2)
	key := e.passed(t, &base)
	unpassed := e.verifying(t, &base)
	scan := core.MergeScan{
		Landed:  []core.Landing{{Key: key, Base: &other}, {Key: unpassed, Base: &base}},
		Checked: []string{key},
	}
	res, err := e.st.MergeCheck(e.ctx, apptest.RepoA, scan, core.System)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Merged) != 0 || len(res.Skipped) != 2 {
		t.Fatalf("stale scan = %+v", res)
	}
	if c := e.card(t, key); c.Status != "verifying" || c.MergeChecks != 0 {
		t.Fatalf("stale scan changed the card: status %s, checks %d", c.Status, c.MergeChecks)
	}
	scan.Landed = []core.Landing{{Key: key, Base: &base}}
	if res, err = e.st.MergeCheck(e.ctx, apptest.RepoA, scan, core.System); err != nil || len(res.Merged) != 1 {
		t.Fatalf("current scan = %+v, %v", res, err)
	}
	null := e.passed(t, nil)
	scan = core.MergeScan{Landed: []core.Landing{{Key: null, Base: &base}}}
	if res, _ = e.st.MergeCheck(e.ctx, apptest.RepoA, scan, core.System); len(res.Merged) != 0 {
		t.Fatalf("base set on a NULL-base card merged it: %+v", res)
	}
}

func TestWithMergeCheckJoinsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	newTestServer(zerolog.Nop(), apptest.OpenStore(t), WithMergeCheck(ctx, &wg))
	cancel()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("merge check loop not joined after cancel")
	}
}

func TestMergeCheckLimitBlocks(t *testing.T) {
	e := newMCEnv(t, "version: 1\nmerge_check:\n  interval: 1m\n  limit: 2\n")
	e.rd.Push(mcURL, e.commit(1))
	base := apptest.SHA(1)
	key := e.passed(t, &base)
	e.check(t)
	e.advance(time.Minute)
	e.check(t)
	c := e.card(t, key)
	if c.Status != "blocked" || c.MergeChecks != 2 {
		t.Fatalf("status %s, checks %d", c.Status, c.MergeChecks)
	}
}

func TestMergeCheckWaitsForStackedBase(t *testing.T) {
	e := newMCEnv(t, "version: 1\nmerge_check:\n  interval: 1m\n  limit: 2\n")
	e.rd.Push(mcURL, e.commit(1))
	start := apptest.SHA(1)
	base := e.verifying(t, &start)
	top := e.passed(t, &start)
	if _, err := e.st.StackCard(e.ctx, top, &base, e.held[top]); err != nil {
		t.Fatal(err)
	}
	// The base takes far longer than limit × interval to land.
	for range 10 {
		e.check(t)
		e.advance(time.Minute)
	}
	if c := e.card(t, top); c.Status != "verifying" || c.MergeChecks != 0 {
		t.Fatalf("stacked card while its base waits: status %s, checks %d", c.Status, c.MergeChecks)
	}

	e.pass(t, base)
	e.rd.Push(mcURL, e.commit(2, base))
	e.check(t)
	if c := e.card(t, base); c.Status != "merged" {
		t.Fatalf("base = %s", c.Status)
	}
	if c := e.card(t, top); c.Status != "verifying" || c.MergeChecks != 0 {
		t.Fatalf("stacked card after its base merged: status %s, checks %d", c.Status, c.MergeChecks)
	}
	e.check(t)
	if c := e.card(t, top); c.MergeChecks != 1 {
		t.Fatalf("first check after the base merged = %d, want 1", c.MergeChecks)
	}
	e.advance(time.Minute)
	e.rd.Push(mcURL, e.commit(3, top))
	e.check(t)
	if c := e.card(t, top); c.Status != "merged" {
		t.Fatalf("stacked card = %s", c.Status)
	}
}

// TestCloseLandedBaseKeepsStack: a base closed once its trailer is on the default branch, even
// after its verify base, blocks none of the cards stacked on it, and they merge on their own trailer.
func TestCloseLandedBaseKeepsStack(t *testing.T) {
	e := newMCEnv(t, "")
	e.rd.Push(mcURL, e.commit(1))
	start := apptest.SHA(1)
	base := e.passed(t, &start)
	top := e.passed(t, &start)
	if _, err := e.st.StackCard(e.ctx, top, &base, e.held[top]); err != nil {
		t.Fatal(err)
	}
	e.rd.Push(mcURL, e.commit(2, base))
	// The base came back to verifying after it landed, with a later verify base.
	later := apptest.SHA(2)
	if err := e.st.SetVerifyBase(e.ctx, base, &later); err != nil {
		t.Fatal(err)
	}

	closed, err := e.mc.closeCard(e.ctx, base, "PR merged", core.Actor{Kind: "human", Name: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if len(closed.StackedBlocked) != 0 || !slices.Equal(closed.StackedRestarted, []string{top}) {
		t.Fatalf("blocked %v, restarted %v", closed.StackedBlocked, closed.StackedRestarted)
	}
	e.rd.Push(mcURL, e.commit(3, top))
	e.check(t)
	if c := e.card(t, top); c.Status != "merged" {
		t.Fatalf("stacked card = %s", c.Status)
	}
}

// TestCloseUnlandedBaseBlocksStack: a base whose trailer is not on the default branch, or cannot be
// read, blocks the cards stacked on it, saying only that the board did not see it land. The
// stacked card, unblocked and back in verifying, keeps its verify base and merges on the trailer
// that landed before its new move to verifying.
func TestCloseUnlandedBaseBlocksStack(t *testing.T) {
	human := core.Actor{Kind: "human", Name: "local"}
	for _, unreadable := range []bool{false, true} {
		e := newMCEnv(t, "")
		e.rd.Push(mcURL, e.commit(1))
		start := apptest.SHA(1)
		base := e.passed(t, &start)
		top := e.passed(t, &start)
		if _, err := e.st.StackCard(e.ctx, top, &base, e.held[top]); err != nil {
			t.Fatal(err)
		}
		e.rd.Push(mcURL, e.commit(2, top))
		if unreadable {
			e.rd.ScanErr = &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
		}
		closed, err := e.mc.closeCard(e.ctx, base, "dropped", human)
		if err != nil || !slices.Equal(closed.StackedBlocked, []string{top}) {
			t.Fatalf("unreadable %v: blocked %v, %v", unreadable, closed.StackedBlocked, err)
		}
		c := e.card(t, top)
		if c.Status != "blocked" || strings.Contains(c.Activity[len(c.Activity)-1].Text, "without merging") {
			t.Fatalf("stacked card = %s, %q", c.Status, c.Activity[len(c.Activity)-1].Text)
		}
		e.rd.ScanErr = nil

		if _, err := e.st.Unblock(e.ctx, top, "processing", "its work landed", human); err != nil {
			t.Fatal(err)
		}
		e.rd.Push(mcURL, e.commit(3))
		c, err = e.st.PickCard(e.ctx, top, nil, apptest.Worker)
		if err != nil {
			t.Fatal(err)
		}
		e.held[top] = core.Actor{Kind: apptest.Worker.Kind, Name: apptest.Worker.Name, Token: c.PickToken}
		if _, err := e.st.SetStatus(e.ctx, top, "verifying", "again", e.held[top]); err != nil {
			t.Fatal(err)
		}
		if c = e.mc.recordBase(e.ctx, e.card(t, top)); c.VerifyBase == nil || *c.VerifyBase != start {
			t.Fatalf("verify base = %v, want %s", c.VerifyBase, start)
		}
		e.pass(t, top)
		e.check(t)
		if c := e.card(t, top); c.Status != "merged" {
			t.Fatalf("unreadable %v: stacked card = %s", unreadable, c.Status)
		}
	}
}

// TestUnblockLandedBaseToClosed: a blocked base unblocked to closed through the API once its
// trailer landed leaves the cards stacked on it as they are.
func TestUnblockLandedBaseToClosed(t *testing.T) {
	rd := apptest.NewReader()
	rd.Push(mcURL, gitsrc.Commit{SHA: apptest.SHA(1), At: time.Now()})
	srv := mcpServerWith(t, rd)
	sess := mcpSession(t, srv.URL)
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": apptest.Worker.Name}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", a("url", mcURL))
	toks := map[string]string{}
	var keys []string
	for range 2 {
		key := call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"done"})).Key
		call[cardsOut](t, sess, "card_queue", a("key", key))
		toks[key] = call[pickOut](t, sess, "card_pick", a("key", key)).PickToken
		keys = append(keys, key)
	}
	base, top := keys[0], keys[1]
	h := func(key string, kv ...any) map[string]any {
		return a(append([]any{"key", key, "pick_token", toks[key]}, kv...)...)
	}
	for _, to := range []string{"planning", "processing", "verifying"} {
		call[core.Card](t, sess, "card_status", h(top, "to", to, "text", "to "+to))
	}
	call[core.Card](t, sess, "card_pass", h(top, "text", "green"))
	call[core.Card](t, sess, "card_link", h(top, "stacked_on", base))
	call[core.Card](t, sess, "card_block", h(base, "text", "stuck"))
	rd.Push(mcURL, gitsrc.Commit{SHA: apptest.SHA(2), Trailers: []string{base}, At: time.Now()})

	post := func(key, body string) {
		req, err := http.NewRequest("POST", srv.URL+"/api/v1/cards/"+key+"/unblock", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("unblock %s = %d", key, res.StatusCode)
		}
	}
	post(base, `{"to":"closed","text":"PR merged"}`)
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": base}); got.Status != "closed" {
		t.Fatalf("base = %s", got.Status)
	}
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": top}); got.Status != "verifying" || got.PassedAt == nil {
		t.Fatalf("stacked card = %s, passed %v", got.Status, got.PassedAt)
	}
}

func TestMergeCheckUnreadableCountsNothing(t *testing.T) {
	e := newMCEnv(t, "")
	e.rd.Push(mcURL, e.commit(1))
	base := apptest.SHA(1)
	key := e.passed(t, &base)
	e.rd.ScanErr = &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited}
	e.check(t)
	if c := e.card(t, key); c.Status != "verifying" || c.MergeChecks != 0 {
		t.Fatalf("status %s, checks %d", c.Status, c.MergeChecks)
	}
	r := e.repo(t)
	if r.ReadStatus != core.ReadUnreadable || r.LastReadError == nil || !strings.Contains(*r.LastReadError, "rate_limited") {
		t.Fatalf("repo = %+v", r)
	}

	e.rd.ScanErr = nil
	e.rd.SetErr(mcURL, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	e.check(t)
	if c := e.card(t, key); c.MergeChecks != 0 {
		t.Fatalf("probe failure counted a check: %d", c.MergeChecks)
	}
}

func TestMergeCheckIntervalGate(t *testing.T) {
	e := newMCEnv(t, "version: 1\nmerge_check:\n  interval: 10m\n")
	if _, err := e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "task", Subject: "open"}, apptest.Worker); err != nil {
		t.Fatal(err)
	}
	e.mc.checkAll(e.ctx)
	e.mc.checkAll(e.ctx)
	if n := len(e.rd.Probed()); n != 1 {
		t.Fatalf("probes within the interval = %d, want 1", n)
	}
	e.advance(9 * time.Minute)
	e.mc.checkAll(e.ctx)
	if n := len(e.rd.Probed()); n != 1 {
		t.Fatalf("probes before the interval = %d, want 1", n)
	}
	e.advance(time.Minute)
	e.mc.checkAll(e.ctx)
	if n := len(e.rd.Probed()); n != 2 {
		t.Fatalf("probes after the interval = %d, want 2", n)
	}
}

func TestMergeCheckSkipsRepoWithoutOpenCards(t *testing.T) {
	e := newMCEnv(t, "")
	e.mc.checkAll(e.ctx)
	if n := len(e.rd.Probed()); n != 0 {
		t.Fatalf("probes = %d, want 0", n)
	}
}

func TestMergeCheckRunStopsOnCancel(t *testing.T) {
	e := newMCEnv(t, "")
	if _, err := e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "task", Subject: "open"}, apptest.Worker); err != nil {
		t.Fatal(err)
	}
	e.mc.tick = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.mc.Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(e.rd.Probed()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("Run never checked the repository")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// TestStatusRecordsVerifyBase: the move to verifying records the default-branch head, and a card
// that comes back to verifying, by its holder or an unblock, keeps the base it first recorded.
func TestStatusRecordsVerifyBase(t *testing.T) {
	rd := apptest.NewReader()
	rd.Push(mcURL, gitsrc.Commit{SHA: apptest.SHA(1)})
	srv := mcpServerWith(t, rd)
	sess := mcpSession(t, srv.URL)
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": apptest.Worker.Name}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", a("url", mcURL))
	key := call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"done"})).Key
	k := func(kv ...any) map[string]any { return a(append([]any{"key", key}, kv...)...) }
	call[cardsOut](t, sess, "card_queue", k())
	tok := call[pickOut](t, sess, "card_pick", k()).PickToken
	h := func(kv ...any) map[string]any { return k(append([]any{"pick_token", tok}, kv...)...) }
	var c core.Card
	for _, to := range []string{"planning", "processing", "verifying"} {
		c = call[core.Card](t, sess, "card_status", h("to", to, "text", "to "+to))
		if to != "verifying" && c.VerifyBase != nil {
			t.Fatalf("%s: verify base %v", to, *c.VerifyBase)
		}
	}
	if c.VerifyBase == nil || *c.VerifyBase != apptest.SHA(1) {
		t.Fatalf("verify base = %v", c.VerifyBase)
	}

	call[core.Card](t, sess, "card_fail", h("text", "red"))
	rd.Push(mcURL, gitsrc.Commit{SHA: apptest.SHA(2)})
	if c = call[core.Card](t, sess, "card_status", h("to", "verifying", "text", "again")); c.VerifyBase == nil || *c.VerifyBase != apptest.SHA(1) {
		t.Fatalf("re-entered verify base = %v", c.VerifyBase)
	}

	call[core.Card](t, sess, "card_block", h("text", "stuck"))
	rd.SetErr(mcURL, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork})
	req, err := http.NewRequest("POST", srv.URL+"/api/v1/cards/"+key+"/unblock", strings.NewReader(`{"to":"verifying","text":"retry"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("unblock = %d", res.StatusCode)
	}
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": key}); got.Status != "verifying" || got.VerifyBase == nil || *got.VerifyBase != apptest.SHA(1) {
		t.Fatalf("unblocked card = %s, base %v", got.Status, got.VerifyBase)
	}
}

func TestWithMergeCheckNilWaitGroup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	newTestServer(zerolog.Nop(), apptest.OpenStore(t), WithMergeCheck(ctx, nil))
}

func TestMergeCheckLogsReadStatusChanges(t *testing.T) {
	e := newMCEnv(t, "")
	var logs bytes.Buffer
	e.mc.logger = zerolog.New(&logs)
	e.rd.Push(mcURL, e.commit(1))
	base := apptest.SHA(1)
	e.passed(t, &base)
	lines := func() string { s := logs.String(); logs.Reset(); return s }

	e.check(t) // first read: unknown -> ok, nothing to report
	if s := lines(); strings.Contains(s, "readable again") || strings.Contains(s, "repository unreadable") {
		t.Fatalf("first ok read logged %s", s)
	}
	e.rd.SetErr(mcURL, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	e.check(t)
	if s := lines(); !strings.Contains(s, `"level":"warn"`) || !strings.Contains(s, `"was":"ok"`) || !strings.Contains(s, "auth") {
		t.Fatalf("ok -> unreadable logged %s", s)
	}
	e.check(t)
	if s := lines(); strings.Contains(s, "repository unreadable") {
		t.Fatalf("unreadable -> unreadable logged %s", s)
	}
	e.rd.SetErr(mcURL, &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited})
	e.check(t)
	if s := lines(); !strings.Contains(s, `"level":"warn"`) || !strings.Contains(s, "rate_limited") {
		t.Fatalf("rate limit logged %s", s)
	}
	e.rd.SetErr(mcURL, nil)
	e.rd.ScanErr = &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited}
	e.advance(48 * time.Hour)
	e.check(t) // a rate limit in the commit scan, while already unreadable
	if s := lines(); !strings.Contains(s, `"level":"warn"`) || !strings.Contains(s, "rate_limited") {
		t.Fatalf("scan rate limit logged %s", s)
	}
	e.rd.ScanErr = nil
	e.check(t)
	if s := lines(); !strings.Contains(s, `"level":"info"`) || !strings.Contains(s, "readable again") {
		t.Fatalf("unreadable -> ok logged %s", s)
	}
	e.rd.SetFile(mcURL, "version: 1\nrate_limited: 1\n")
	e.rd.SetErr(mcURL, nil)
	e.check(t) // ok -> unreadable (bad rules) warns once; the next bad read is not a rate limit
	lines()
	if r := e.repo(t); r.LastReadError == nil || !strings.Contains(*r.LastReadError, "rate_limited") {
		t.Fatalf("rules error = %q, want one that mentions rate_limited", *r.LastReadError)
	}
	e.check(t)
	if s := lines(); strings.Contains(s, "repository unreadable") {
		t.Fatalf("a rules error mentioning rate_limited logged %s", s)
	}
}

// TestMergeCheckIgnoresShortKeyTrailer checks that a trailer naming only the short key CO-<ID> does not merge
// the card: the merge check reads the full key CO-<HASH>-<ID> alone.
func TestMergeCheckIgnoresShortKeyTrailer(t *testing.T) {
	e := newMCEnv(t, "")
	e.rd.Push(mcURL, e.commit(1))
	base := apptest.SHA(1)
	key := e.passed(t, &base)
	e.advance(time.Minute)
	e.rd.Push(mcURL, e.commit(2, "CO-1"))
	e.advance(15 * time.Minute)
	e.check(t)
	if c := e.card(t, key); c.Status != "verifying" || c.MergeChecks != 1 {
		t.Fatalf("after a short-key trailer: status %s, checks %d", c.Status, c.MergeChecks)
	}

	e.advance(time.Minute)
	e.rd.Push(mcURL, e.commit(3, key))
	e.advance(15 * time.Minute)
	e.check(t)
	if c := e.card(t, key); c.Status != "merged" {
		t.Fatalf("after the full-key trailer: status %s", c.Status)
	}
}

// TestMergeCheckKeepsAgentRulesWithoutRemoteFile: with no .cardout.yaml on the default branch,
// the merge check keeps the rules an agent sent and the repository stays readable; once the
// file is pushed, the remote rules take over.
func TestMergeCheckKeepsAgentRulesWithoutRemoteFile(t *testing.T) {
	e := newMCEnv(t, "")
	e.check(t)
	r := e.repo(t)
	if r.ReadStatus != core.ReadOK || deref(r.RulesFile) != core.RulesFileMissing || deref(r.RulesSource) != core.SourceRemote {
		t.Fatalf("repo without a rules file = %+v", r)
	}

	if _, _, err := e.st.SyncRules(e.ctx, apptest.RepoA, []byte("version: 1\nverify:\n  - from agent\n"), core.SourceAgent, apptest.Worker); err != nil {
		t.Fatal(err)
	}
	e.advance(time.Hour)
	e.check(t)
	r = e.repo(t)
	rules, err := e.st.GetRules(e.ctx, apptest.RepoA)
	if err != nil || !slices.Equal(rules.Verify, []string{"from agent"}) {
		t.Fatalf("rules after a check without a file = %+v, %v", rules, err)
	}
	if r.ReadStatus != core.ReadOK || r.LastReadError != nil || deref(r.RulesSource) != core.SourceAgent ||
		deref(r.RulesSyncedBy) != apptest.Worker.Name || deref(r.RulesFile) != core.RulesFileMissing {
		t.Fatalf("repo after a check without a file = %+v", r)
	}

	e.rd.SetFile(mcURL, "version: 1\nverify:\n  - from remote\n")
	e.advance(time.Hour)
	e.check(t)
	r = e.repo(t)
	rules, err = e.st.GetRules(e.ctx, apptest.RepoA)
	if err != nil || !slices.Equal(rules.Verify, []string{"from remote"}) {
		t.Fatalf("rules after the file was pushed = %+v, %v", rules, err)
	}
	if deref(r.RulesSource) != core.SourceRemote || deref(r.RulesFile) != core.RulesFilePresent {
		t.Fatalf("repo after the file was pushed = %+v", r)
	}
}

// TestReadLaterQueuesOneReadPerRepo: repeated asks to read a repository while its read waits
// for a slot queue that one read only.
func TestReadLaterQueuesOneReadPerRepo(t *testing.T) {
	e := newMCEnv(t, "")
	repos, err := e.st.ListReadable(e.ctx)
	if err != nil || len(repos) != 1 {
		t.Fatalf("repos = %v %v", repos, err)
	}
	for range cap(e.mc.reads) {
		e.mc.reads <- struct{}{}
	}
	for range 5 {
		e.mc.readLater(repos[0].Hash)
	}
	for range cap(e.mc.reads) {
		<-e.mc.reads
	}
	e.mc.drain()
	e.rd.Mu.Lock()
	defer e.rd.Mu.Unlock()
	if n := len(e.rd.Probes); n != 1 {
		t.Fatalf("reads = %d, want 1", n)
	}
}

// TestMergeCheckRulesChangeBlocked: a card blocked on a rules change merges once its trailer lands
// after its verify base, clearing its cause; a trailer before the base and a card blocked with any
// other cause are left alone.
func TestMergeCheckRulesChangeBlocked(t *testing.T) {
	e := newMCEnv(t, "")
	block := func(key, cause string) {
		t.Helper()
		if _, err := e.st.BlockCard(e.ctx, key, "waits on a human", cause, e.held[key]); err != nil {
			t.Fatal(err)
		}
	}
	e.rd.Push(mcURL, e.commit(1, apptest.KeyA(1), apptest.KeyA(2))) // earlier PRs of the same cards
	base := apptest.SHA(1)
	rules := e.verifying(t, &base)
	other := e.verifying(t, &base)
	block(rules, core.BlockRulesChange)
	block(other, core.BlockQuestion)

	e.check(t)
	if c := e.card(t, rules); c.Status != "blocked" || c.MergeChecks != 0 {
		t.Fatalf("before landing: status %s, checks %d", c.Status, c.MergeChecks)
	}

	e.advance(time.Minute)
	e.rd.Push(mcURL, e.commit(2, rules, other))
	e.check(t)
	c := e.card(t, rules)
	if c.Status != "merged" || c.BlockCause != nil {
		t.Fatalf("after landing: status %s, blockCause %v", c.Status, c.BlockCause)
	}
	if o := e.card(t, other); o.Status != "blocked" || o.BlockCause == nil || *o.BlockCause != core.BlockQuestion {
		t.Fatalf("other cause: status %s, blockCause %v", o.Status, o.BlockCause)
	}
}
