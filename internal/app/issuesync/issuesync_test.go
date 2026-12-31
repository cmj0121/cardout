package issuesync

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

type syncEnv struct {
	path   string
	st     store.Store // publishes on b
	b      *notify.Broker
	api    *apptest.IssueAPI
	sync   *Syncer
	linked string // the card linked to issue #4
	plain  string // a card linked to no issue
}

func newSyncEnv(t *testing.T) *syncEnv {
	t.Helper()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cardout.db")
	raw := apptest.OpenStoreAt(t, path, sqlstore.WithSecret(box))
	ctx := context.Background()
	token := apptest.OwnToken
	repo, err := raw.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/issues", Token: &token})
	if err != nil {
		t.Fatal(err)
	}
	out, err := raw.ImportIssues(ctx, repo.Hash, []core.NewIssue{{
		Issue: core.Issue{Number: 4, URL: "https://github.com/octo/issues/issues/4"}, Type: "task", Subject: "crash"}}, apptest.Ada)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := raw.CreateCard(ctx, core.NewCard{Repo: repo.Hash, Type: "task", Subject: "plain"}, apptest.Ada)
	if err != nil {
		t.Fatal(err)
	}
	b := notify.NewBroker(zerolog.Nop(), notify.DefaultCaps)
	st := notify.Wrap(raw, b, nil)
	api := apptest.NewIssueAPI()
	return &syncEnv{path: path, st: st, b: b, api: api, sync: New(st, api, repocreds.New(st, nil, nil), 0, wakeOf(b), zerolog.Nop()),
		linked: out.Imported[0].Key, plain: plain.Key}
}

// run syncs every due card once and returns the GitHub calls made.
func (e *syncEnv) run(t *testing.T) []string {
	t.Helper()
	e.sync.syncAll(context.Background())
	return e.api.Take()
}

func (e *syncEnv) card(t *testing.T, key string) core.Card {
	t.Helper()
	c, err := e.st.GetCard(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wantCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("GitHub calls:\n got %q\nwant %q", got, want)
	}
}

func TestWritesEachCommentOnce(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	wantCalls(t, e.run(t)) // the created event is not synced
	if _, err := e.st.Comment(ctx, e.linked, "Seen on **macOS**.", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	ac := []string{"it starts"}
	if _, err := e.st.UpdateCard(ctx, e.linked, core.CardPatch{AC: &ac}, apptest.Ada); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.QueueCard(ctx, e.linked, "", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	agent := core.Actor{Kind: "agent", Name: "claude-1"}
	picked, err := e.st.PickCard(ctx, e.linked, nil, agent)
	if err != nil {
		t.Fatal(err)
	}
	agent.Token = picked.PickToken
	if _, err := e.st.Comment(ctx, e.linked, "Working on it.", agent); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t),
		"comment #4 Comment by `ada` on card `"+e.linked+"`:\n\nSeen on **macOS**.",
		"comment #4 Comment by agent `claude-1` on card `"+e.linked+"`:\n\nWorking on it.")
	wantCalls(t, e.run(t))
	if _, err := e.st.Comment(ctx, e.linked, "Fixed.", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Reply(ctx, e.linked, "Same crash here.", core.Actor{Kind: "agent", Name: "codex-1"}); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t),
		"comment #4 Comment by `ada` on card `"+e.linked+"`:\n\nFixed.",
		"comment #4 Comment by agent `codex-1` on card `"+e.linked+"`:\n\nSame crash here.")
}

// TestSkipsTheReviewRoundNotice: a card blocked at its review round limit posts nothing
// to its issue, neither the block nor CardOut's notice beside it.
func TestSkipsTheReviewRoundNotice(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	agent := core.Actor{Kind: "agent", Name: "claude-1"}
	if _, _, err := e.st.SyncRules(ctx, e.card(t, e.linked).Repo, []byte("version: 1\nblocked:\n  max_review_rounds: 1\n"), core.SourceAgent, agent); err != nil {
		t.Fatal(err)
	}
	ac := []string{"it starts"}
	if _, err := e.st.UpdateCard(ctx, e.linked, core.CardPatch{AC: &ac}, apptest.Ada); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.QueueCard(ctx, e.linked, "", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	picked, err := e.st.PickCard(ctx, e.linked, nil, agent)
	if err != nil {
		t.Fatal(err)
	}
	agent.Token = picked.PickToken
	for _, to := range []string{"planning", "processing", "verifying"} {
		if _, err := e.st.SetStatus(ctx, e.linked, to, "next", agent); err != nil {
			t.Fatal(err)
		}
	}
	card, err := e.st.RequestChanges(ctx, e.linked, "Needs a test.", agent)
	if err != nil || card.Status != "blocked" || !strings.Contains(card.Activity[len(card.Activity)-1].Text, "Review round limit reached") {
		t.Fatalf("RequestChanges = %+v, %v", card, err)
	}
	wantCalls(t, e.run(t))
}

func TestClosesMergedAsCompleted(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	repo := e.card(t, e.linked).Repo
	res, err := e.st.MergeReport(ctx, repo, []string{e.linked}, nil, core.Actor{Kind: "agent", Name: "claude-1"})
	if err != nil || !slices.Equal(res.Merged, []string{e.linked}) {
		t.Fatalf("MergeReport = %+v, %v", res, err)
	}
	wantCalls(t, e.run(t), "open? #4", "close #4 completed")
	// Closing the merged card later leaves the closed issue alone.
	if _, err := e.st.CloseMerged(ctx, repo, "Tidy up", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t), "open? #4")
}

func TestClosesClosedAsNotPlannedWithTheReason(t *testing.T) {
	e := newSyncEnv(t)
	if _, err := e.st.CloseCard(context.Background(), e.linked, "Duplicate of #3.", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t), "open? #4",
		"comment #4 Card `"+e.linked+"` was closed as not planned by `ada`:\n\nDuplicate of #\u200d3.",
		"close #4 not_planned")
	wantCalls(t, e.run(t))
}

func TestLeavesAClosedIssueAlone(t *testing.T) {
	e := newSyncEnv(t)
	e.api.Closed[4] = true
	if _, err := e.st.CloseCard(context.Background(), e.linked, "Won't do.", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t), "open? #4")
	wantCalls(t, e.run(t))
}

func TestRetriesAFailureAndShowsIt(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	e.run(t)
	ch, cancel, _ := e.b.Subscribe(notify.Subscriber{Workspace: core.DefaultWorkspace, Repo: e.card(t, e.linked).Repo})
	defer cancel()
	e.api.Fail = &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	if _, err := e.st.Comment(ctx, e.linked, "first", apptest.Ada); err != nil {
		t.Fatalf("a failing GitHub failed the card write: %v", err)
	}
	<-ch
	wantCalls(t, e.run(t))
	c := e.card(t, e.linked)
	if s := c.Issue.Sync; s == nil || s.Error != "GitHub is unavailable" || s.Attempts != 1 || s.NextAt == "" {
		t.Fatalf("sync after a failure = %+v", s)
	}
	if got := c.Activity[len(c.Activity)-1]; got.Kind != "comment" || got.Text != "first" {
		t.Fatalf("the card lost its comment: %+v", got)
	}
	if got := <-ch; got.Kind != "cards" || !slices.Equal(got.Keys, []string{e.linked}) {
		t.Fatalf("change after a failure = %+v, want the card republished", got)
	}

	e.api.Fail = nil
	wantCalls(t, e.run(t)) // not due before the backoff ends
	// Bring the next attempt forward, as if the backoff had passed.
	if err := e.st.IssueSyncFailed(ctx, e.linked, "GitHub is unavailable", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	e.api.Fail = &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	e.sync.now = func() time.Time { return time.Now().Add(-2 * time.Hour) }
	e.run(t)
	c = e.card(t, e.linked)
	if s := c.Issue.Sync; s == nil || s.Attempts != 3 || !strings.Contains(s.Error, "refused the repository's token") {
		t.Fatalf("sync after a second failure = %+v", s)
	}
	if strings.Contains(render(c), apptest.OwnToken) {
		t.Fatal("the token leaked into the card")
	}
	e.api.Fail = nil
	wantCalls(t, e.run(t), "comment #4 Comment by `ada` on card `"+e.linked+"`:\n\nfirst")
	if s := e.card(t, e.linked).Issue.Sync; s != nil {
		t.Fatalf("sync after the retry = %+v, want cleared", s)
	}
	wantCalls(t, e.run(t))
}

// render renders a card as the board receives it.
func render(c core.Card) string { return fmt.Sprintf("%+v %+v", c, *c.Issue.Sync) }

func TestNeedsAWritableGitHubRepo(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	repo := e.card(t, e.linked).Repo
	if _, err := e.st.UpdateRepo(ctx, repo, core.RepoPatch{SetToken: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Comment(ctx, e.linked, "hello", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t))
	if s := e.card(t, e.linked).Issue.Sync; s == nil || !strings.Contains(s.Error, "no GitHub token") {
		t.Fatalf("sync without a token = %+v", s)
	}
}

func TestSendsNothingForACardWithoutAnIssue(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	e.run(t)
	if _, err := e.st.Comment(ctx, e.plain, "hello", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CloseCard(ctx, e.plain, "not needed", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	e.api.Fail = fmt.Errorf("no request expected")
	wantCalls(t, e.run(t))
	if c := e.card(t, e.plain); c.Issue != nil {
		t.Fatalf("plain card issue = %+v", c.Issue)
	}
}

func TestSyncBackoff(t *testing.T) {
	for n, want := range map[int]time.Duration{1: time.Minute, 2: 2 * time.Minute, 6: 32 * time.Minute, 7: time.Hour, 50: time.Hour} {
		if got := syncBackoff(n); got != want {
			t.Errorf("syncBackoff(%d) = %v, want %v", n, got, want)
		}
	}
}

func TestKeepsCardTextInert(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	if _, err := e.st.Comment(ctx, e.linked, "cc @octocat, see #1, GH-2 and octo/repo#3; mail a@b.c; tag #v2", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	const z = "‍"
	wantCalls(t, e.run(t), "comment #4 Comment by `ada` on card `"+e.linked+"`:\n\n"+
		"cc @"+z+"octocat, see #"+z+"1, GH-"+z+"2 and octo/repo#"+z+"3; mail a@"+z+"b.c; tag #v2")
}

func TestActorNameCodeSpan(t *testing.T) {
	for name, want := range map[string]string{
		"ada":       "`ada`",
		"a`b":       "``a`b``",
		"`@x`":      "`` `@x` ``",
		"x``y @all": "```x``y @all```",
	} {
		if got := actorName(core.Actor{Kind: "human", Name: name}); got != want {
			t.Errorf("actorName(%q) = %q, want %q", name, got, want)
		}
	}
	if got := actorName(core.Actor{Kind: "agent", Name: "c`1"}); got != "agent ``c`1``" {
		t.Errorf("agent actorName = %q", got)
	}
}

// TestRunSyncsOnEveryCardChange: Run syncs a comment as soon as the card change wakes it, and
// returns once its context ends.
func TestRunSyncsOnEveryCardChange(t *testing.T) {
	e := newSyncEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.sync.Run(ctx); close(done) }()
	if _, err := e.st.Comment(ctx, e.linked, "hello", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var got []string
	for len(got) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("Run did not sync the comment")
		}
		time.Sleep(5 * time.Millisecond)
		got = e.api.Take()
	}
	wantCalls(t, got, "comment #4 Comment by `ada` on card `"+e.linked+"`:\n\nhello")
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// TestSyncsEveryWorkspace: the sync reaches the issues of every workspace's repositories.
func TestSyncsEveryWorkspace(t *testing.T) {
	ctx := context.Background()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cardout.db")
	raw := apptest.OpenStoreAt(t, path, sqlstore.WithSecret(box))
	apptest.ExecAt(t, path, "INSERT INTO workspaces (slug, name, plan, created_at) VALUES ('acme', 'Acme', 'unlimited', 't')")
	acme, err := raw.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	b := notify.NewBroker(zerolog.Nop(), notify.DefaultCaps)
	st := notify.Wrap(raw, b, nil)
	gh := apptest.NewIssueAPI()
	is := New(st, gh, repocreds.New(st, nil, nil), 0, wakeOf(b), zerolog.Nop())
	token := apptest.OwnToken
	for i, ws := range []int64{core.DefaultWorkspace, acme} {
		// the same GitHub repository, registered in each workspace
		const url = "https://github.com/octo/issues"
		repo, err := st.CreateRepo(ctx, core.NewRepo{URL: url, Workspace: ws, Token: &token})
		if err != nil {
			t.Fatal(err)
		}
		imp, err := st.ImportIssues(ctx, repo.Hash, []core.NewIssue{{
			Issue: core.Issue{Number: 4 + i, URL: url + "/issues/" + string(rune('4'+i))}, Type: "task", Subject: "s"}}, apptest.Ada)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Comment(ctx, imp.Imported[0].Key, "hello", apptest.Ada); err != nil {
			t.Fatal(err)
		}
	}
	is.syncAll(ctx)
	calls := strings.Join(gh.Take(), "\n")
	for _, n := range []string{"#4", "#5"} {
		if !strings.Contains(calls, "comment "+n) {
			t.Fatalf("issue sync wrote nothing to issue %s:\n%s", n, calls)
		}
	}
}

// slowAPI answers no issue write until the request's context ends.
type slowAPI struct{ *apptest.IssueAPI }

func (slowAPI) CommentIssue(ctx context.Context, _, _ string, _ int, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestGitHubNotAnsweringInTime: a request GitHub does not answer within the timeout fails the
// attempt, and the card says so.
func TestGitHubNotAnsweringInTime(t *testing.T) {
	old := timeout
	timeout = 20 * time.Millisecond
	t.Cleanup(func() { timeout = old })
	e := newSyncEnv(t)
	e.sync.gh = slowAPI{e.api}
	if _, err := e.st.Comment(context.Background(), e.linked, "hello", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t))
	if s := e.card(t, e.linked).Issue.Sync; s == nil || s.Error != "GitHub did not answer in time" {
		t.Fatalf("sync after a timeout = %+v", s)
	}
}

// brokenStore is a store that fails the calls of the sync named in fails.
type brokenStore struct {
	Store
	fails string
}

func (b brokenStore) IssueSyncDue(ctx context.Context, limit int) ([]core.IssueSync, error) {
	if strings.Contains(b.fails, "due") {
		return nil, errors.New("boom")
	}
	return b.Store.IssueSyncDue(ctx, limit)
}

func (b brokenStore) IssueSynced(ctx context.Context, key string, seq int64) (bool, error) {
	if strings.Contains(b.fails, "synced") {
		return false, errors.New("boom")
	}
	return b.Store.IssueSynced(ctx, key, seq)
}

func (b brokenStore) IssueSyncFailed(ctx context.Context, key, msg string, next time.Time) error {
	if strings.Contains(b.fails, "failed") {
		return errors.New("boom")
	}
	return b.Store.IssueSyncFailed(ctx, key, msg, next)
}

// TestStoreFailuresAreLogged: a cursor the store does not take, a failure it does not record and
// a list of due cards it cannot read are each logged; nothing is written to GitHub twice in a run.
func TestStoreFailuresAreLogged(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	logs := &apptest.LogBuf{}
	e.sync.logger = zerolog.New(logs)
	if _, err := e.st.Comment(ctx, e.linked, "hello", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	st := e.sync.st
	e.sync.st = brokenStore{Store: st, fails: "synced"}
	wantCalls(t, e.run(t), "comment #4 Comment by `ada` on card `"+e.linked+"`:\n\nhello")
	if !strings.Contains(logs.String(), "issue sync: cursor not recorded") {
		t.Fatalf("logs = %s", logs)
	}
	e.sync.st = brokenStore{Store: st, fails: "failed"}
	e.api.Fail = &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	wantCalls(t, e.run(t))
	if !strings.Contains(logs.String(), "issue sync: failure not recorded") {
		t.Fatalf("logs = %s", logs)
	}
	e.sync.st = brokenStore{Store: st, fails: "due"}
	wantCalls(t, e.run(t))
	if !strings.Contains(logs.String(), "issue sync: list due cards") {
		t.Fatalf("logs = %s", logs)
	}
}

func TestSyncMessage(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&gitsrc.ReadError{Reason: gitsrc.ReasonAuth}, "GitHub refused the repository's token: replace it under Source, or sign in with GitHub again"},
		{&gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}, "GitHub cannot find the issue, or the repository's token cannot reach it"},
		{&gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited}, "GitHub rate limit reached"},
		{&gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported}, "GitHub refused the request"},
		{&gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}, "GitHub is unavailable"},
		{context.Canceled, "sync interrupted"},
		{nil, "sync interrupted"},
		{errors.New("the repository is not on github.com"), "the repository is not on github.com"},
	} {
		if got := syncMessage(tc.err); got != tc.want {
			t.Errorf("syncMessage(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

// wakeOf is the wake channel a server gives the sync: every workspace's card changes.
func wakeOf(b *notify.Broker) <-chan struct{} {
	w, _ := b.Wake(notify.EveryWorkspace)
	return w
}

// TestClosedRepoWritesNothing: the events of a repository no admin approved stay off GitHub, with no
// failed attempt and no log line however many ticks pass; once approved they are written at once.
func TestClosedRepoWritesNothing(t *testing.T) {
	for _, state := range []string{core.ReviewPending, core.ReviewRejected} {
		t.Run(state, func(t *testing.T) {
			e := newSyncEnv(t)
			ctx := context.Background()
			logs := &apptest.LogBuf{}
			e.sync.logger = zerolog.New(logs).Level(zerolog.InfoLevel)
			hash := e.card(t, e.linked).Repo
			if _, err := e.st.Comment(ctx, e.linked, "Seen.", apptest.Ada); err != nil {
				t.Fatal(err)
			}
			listed, err := e.st.IssueSyncDue(ctx, batch)
			if err != nil || len(listed) != 1 {
				t.Fatalf("due = %+v, %v", listed, err)
			}
			apptest.Review(t, e.path, hash, state)
			for range 3 {
				wantCalls(t, e.run(t))
			}
			// and one listed just before the repository was closed
			e.sync.syncRepo(ctx, hash, listed)
			wantCalls(t, e.api.Take())
			if s := e.card(t, e.linked).Issue.Sync; s != nil || logs.String() != "" {
				t.Errorf("sync state = %+v, log = %s", s, logs.String())
			}
			apptest.Review(t, e.path, hash, core.ReviewApproved)
			wantCalls(t, e.run(t), "comment #4 Comment by `ada` on card `"+e.linked+"`:\n\nSeen.")
		})
	}
}
