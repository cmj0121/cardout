package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// syncAPI records the issue writes of the sync; issues are open unless closed says otherwise,
// and each call fails with fail while it is set.
type syncAPI struct {
	fakeGitHubAPI
	mu     sync.Mutex
	closed map[int]bool
	fail   error
	calls  []string
}

func newSyncAPI() *syncAPI { return &syncAPI{closed: map[int]bool{}} }

func (f *syncAPI) record(token, fullName, call string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if token != ownToken {
		return fmt.Errorf("token %q, want the repository's own", token)
	}
	if fullName != "octo/issues" {
		return &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	if f.fail != nil {
		return f.fail
	}
	f.calls = append(f.calls, call)
	return nil
}

func (f *syncAPI) IssueOpen(_ context.Context, token, fullName string, number int) (bool, error) {
	if err := f.record(token, fullName, fmt.Sprintf("open? #%d", number)); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.closed[number], nil
}

func (f *syncAPI) CommentIssue(_ context.Context, token, fullName string, number int, body string) error {
	return f.record(token, fullName, fmt.Sprintf("comment #%d %s", number, body))
}

func (f *syncAPI) CloseIssue(_ context.Context, token, fullName string, number int, reason string) error {
	if err := f.record(token, fullName, fmt.Sprintf("close #%d %s", number, reason)); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed[number] = true
	return nil
}

// take returns the calls so far and forgets them.
func (f *syncAPI) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

type syncEnv struct {
	st     store.Store // publishes on b
	b      *Broker
	api    *syncAPI
	sync   *IssueSyncer
	linked string // the card linked to issue #4
	plain  string // a card linked to no issue
}

var ada = core.Actor{Kind: "human", Name: "ada"}

func newSyncEnv(t *testing.T) *syncEnv {
	t.Helper()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	raw := openStoreAt(t, filepath.Join(t.TempDir(), "cardout.db"), sqlstore.WithSecret(box))
	ctx := context.Background()
	token := ownToken
	repo, err := raw.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/issues", Token: &token})
	if err != nil {
		t.Fatal(err)
	}
	out, err := raw.ImportIssues(ctx, repo.Hash, []core.NewIssue{{
		Issue: core.Issue{Number: 4, URL: "https://github.com/octo/issues/issues/4"}, Type: "task", Subject: "crash"}}, ada)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := raw.CreateCard(ctx, core.NewCard{Repo: repo.Hash, Type: "task", Subject: "plain"}, ada)
	if err != nil {
		t.Fatal(err)
	}
	b := NewBroker(zerolog.Nop())
	st := Notifying(raw, b)
	api := newSyncAPI()
	return &syncEnv{st: st, b: b, api: api, sync: NewIssueSyncer(st, api, b, zerolog.Nop()),
		linked: out.Imported[0].Key, plain: plain.Key}
}

// run syncs every due card once and returns the GitHub calls made.
func (e *syncEnv) run(t *testing.T) []string {
	t.Helper()
	e.sync.syncAll(context.Background())
	return e.api.take()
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

func TestIssueSyncWritesEachCommentOnce(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	wantCalls(t, e.run(t)) // the created event is not synced
	if _, err := e.st.Comment(ctx, e.linked, "Seen on **macOS**.", ada); err != nil {
		t.Fatal(err)
	}
	ac := []string{"it starts"}
	if _, err := e.st.UpdateCard(ctx, e.linked, core.CardPatch{AC: &ac}, ada); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.QueueCard(ctx, e.linked, "", ada); err != nil {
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
	if _, err := e.st.Comment(ctx, e.linked, "Fixed.", ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t), "comment #4 Comment by `ada` on card `"+e.linked+"`:\n\nFixed.")
}

// TestIssueSyncSkipsTheReviewRoundNotice: a card blocked at its review round limit posts nothing
// to its issue, neither the block nor CardOut's notice beside it.
func TestIssueSyncSkipsTheReviewRoundNotice(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	agent := core.Actor{Kind: "agent", Name: "claude-1"}
	if _, _, err := e.st.SyncRules(ctx, e.card(t, e.linked).Repo, []byte("version: 1\nblocked:\n  max_review_rounds: 1\n"), core.SourceAgent, agent); err != nil {
		t.Fatal(err)
	}
	ac := []string{"it starts"}
	if _, err := e.st.UpdateCard(ctx, e.linked, core.CardPatch{AC: &ac}, ada); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.QueueCard(ctx, e.linked, "", ada); err != nil {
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

func TestIssueSyncClosesMergedAsCompleted(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	repo := e.card(t, e.linked).Repo
	res, err := e.st.MergeReport(ctx, repo, []string{e.linked}, nil, core.Actor{Kind: "agent", Name: "claude-1"})
	if err != nil || !slices.Equal(res.Merged, []string{e.linked}) {
		t.Fatalf("MergeReport = %+v, %v", res, err)
	}
	wantCalls(t, e.run(t), "open? #4", "close #4 completed")
	// Closing the merged card later leaves the closed issue alone.
	if _, err := e.st.CloseMerged(ctx, repo, "Tidy up", ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t), "open? #4")
}

func TestIssueSyncClosesClosedAsNotPlannedWithTheReason(t *testing.T) {
	e := newSyncEnv(t)
	if _, err := e.st.CloseCard(context.Background(), e.linked, "Duplicate of #3.", ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t), "open? #4",
		"comment #4 Card `"+e.linked+"` was closed as not planned by `ada`:\n\nDuplicate of #\u200d3.",
		"close #4 not_planned")
	wantCalls(t, e.run(t))
}

func TestIssueSyncLeavesAClosedIssueAlone(t *testing.T) {
	e := newSyncEnv(t)
	e.api.closed[4] = true
	if _, err := e.st.CloseCard(context.Background(), e.linked, "Won't do.", ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t), "open? #4")
	wantCalls(t, e.run(t))
}

func TestIssueSyncRetriesAFailureAndShowsIt(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	e.run(t)
	ch, cancel, _ := e.b.Subscribe(Subscriber{Workspace: core.DefaultWorkspace, Repo: e.card(t, e.linked).Repo})
	defer cancel()
	e.api.fail = &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	if _, err := e.st.Comment(ctx, e.linked, "first", ada); err != nil {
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

	e.api.fail = nil
	wantCalls(t, e.run(t)) // not due before the backoff ends
	// Bring the next attempt forward, as if the backoff had passed.
	if err := e.st.IssueSyncFailed(ctx, e.linked, "GitHub is unavailable", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	e.api.fail = &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	e.sync.now = func() time.Time { return time.Now().Add(-2 * time.Hour) }
	e.run(t)
	c = e.card(t, e.linked)
	if s := c.Issue.Sync; s == nil || s.Attempts != 3 || !strings.Contains(s.Error, "refused the repository's token") {
		t.Fatalf("sync after a second failure = %+v", s)
	}
	if strings.Contains(render(c), ownToken) {
		t.Fatal("the token leaked into the card")
	}
	e.api.fail = nil
	wantCalls(t, e.run(t), "comment #4 Comment by `ada` on card `"+e.linked+"`:\n\nfirst")
	if s := e.card(t, e.linked).Issue.Sync; s != nil {
		t.Fatalf("sync after the retry = %+v, want cleared", s)
	}
	wantCalls(t, e.run(t))
}

// render renders a card as the board receives it.
func render(c core.Card) string { return fmt.Sprintf("%+v %+v", c, *c.Issue.Sync) }

func TestIssueSyncNeedsAWritableGitHubRepo(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	repo := e.card(t, e.linked).Repo
	if _, err := e.st.UpdateRepo(ctx, repo, core.RepoPatch{SetToken: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Comment(ctx, e.linked, "hello", ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.run(t))
	if s := e.card(t, e.linked).Issue.Sync; s == nil || !strings.Contains(s.Error, "no GitHub token") {
		t.Fatalf("sync without a token = %+v", s)
	}
}

func TestIssueSyncSendsNothingForACardWithoutAnIssue(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	e.run(t)
	if _, err := e.st.Comment(ctx, e.plain, "hello", ada); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CloseCard(ctx, e.plain, "not needed", ada); err != nil {
		t.Fatal(err)
	}
	e.api.fail = fmt.Errorf("no request expected")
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

func TestServerRunsTheIssueSync(t *testing.T) {
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := openStoreAt(t, filepath.Join(t.TempDir(), "cardout.db"), sqlstore.WithSecret(box))
	bg := context.Background()
	token := ownToken
	repo, err := st.CreateRepo(bg, core.NewRepo{URL: "https://github.com/octo/issues", Token: &token})
	if err != nil {
		t.Fatal(err)
	}
	out, err := st.ImportIssues(bg, repo.Hash, []core.NewIssue{{
		Issue: core.Issue{Number: 4, URL: "https://github.com/octo/issues/issues/4"}, Type: "task", Subject: "crash"}}, ada)
	if err != nil {
		t.Fatal(err)
	}
	key := out.Imported[0].Key
	api := newSyncAPI()
	ctx, cancel := context.WithCancel(bg)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	h := newTestServer(zerolog.Nop(), st, WithGitHubAPI(api), WithMergeCheck(ctx, &wg))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/cards/"+key+"/comments", strings.NewReader(`{"text":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("comment = %d %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		api.mu.Lock()
		n := len(api.calls)
		api.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not sync the comment")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := api.take(); len(got) != 1 || !strings.HasPrefix(got[0], "comment #4 ") || !strings.HasSuffix(got[0], "\n\nhello") {
		t.Fatalf("calls = %q", got)
	}
}

func TestIssueSyncKeepsCardTextInert(t *testing.T) {
	e := newSyncEnv(t)
	ctx := context.Background()
	if _, err := e.st.Comment(ctx, e.linked, "cc @octocat, see #1, GH-2 and octo/repo#3; mail a@b.c; tag #v2", ada); err != nil {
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
