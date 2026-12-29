package issuesync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

// newCreateEnv is newSyncEnv with its repository in mode, and creates that hardly wait.
func newCreateEnv(t *testing.T, mode string) *syncEnv {
	t.Helper()
	setGap(t, time.Millisecond)
	e := newSyncEnv(t)
	e.setMode(t, mode)
	return e
}

func setGap(t *testing.T, gap time.Duration) {
	old := createGap
	createGap = gap
	t.Cleanup(func() { createGap = old })
}

func (e *syncEnv) repo(t *testing.T) string { return e.card(t, e.linked).Repo }

func (e *syncEnv) setMode(t *testing.T, mode string) {
	t.Helper()
	yaml := "version: 1\ngithub:\n  issue_sync: " + mode + "\n"
	if _, _, err := e.st.SyncRules(context.Background(), e.repo(t), []byte(yaml), core.SourceRemote, core.System); err != nil {
		t.Fatal(err)
	}
}

// file files a task and returns its key.
func (e *syncEnv) file(t *testing.T, subject string) string {
	t.Helper()
	c, err := e.st.CreateCard(context.Background(), core.NewCard{Repo: e.repo(t), Type: "task", Subject: subject}, apptest.Ada)
	if err != nil {
		t.Fatal(err)
	}
	return c.Key
}

// turn is one turn of Run; it returns the GitHub calls made.
func (e *syncEnv) turn(t *testing.T) []string {
	t.Helper()
	e.pass(context.Background())
	return e.run(t)
}

// pass is one creation pass, its creates included.
func (e *syncEnv) pass(ctx context.Context) {
	e.sync.createAll(ctx)
	e.sync.makers.Wait()
}

// later makes every waiting card due, its last create started long enough ago to look for its issue.
func (e *syncEnv) later(t *testing.T) {
	t.Helper()
	apptest.ExecAt(t, e.path, "UPDATE cards SET issue_sync_at = NULL WHERE issue_number IS NULL")
	apptest.ExecAt(t, e.path, "UPDATE cards SET issue_tried_at = ? WHERE issue_tried_at IS NOT NULL",
		time.Now().Add(-2*listLag).UTC().Format(core.TimeLayout))
}

// due returns the cards IssueCreateDue lists.
func (e *syncEnv) due(t *testing.T) []core.IssueCreate {
	t.Helper()
	due, err := e.st.IssueCreateDue(context.Background(), "", createPerRepo, createLimit)
	if err != nil {
		t.Fatal(err)
	}
	return due
}

func (e *syncEnv) wantLinked(t *testing.T, key string, number int) {
	t.Helper()
	c := e.card(t, key)
	if c.Issue == nil || c.Issue.Number != number || c.Issue.URL != fmt.Sprintf("https://github.com/octo/issues/issues/%d", number) ||
		c.Issue.Sync != nil || c.IssuePending != nil {
		t.Fatalf("%s: issue %+v, pending %+v; want issue #%d", key, c.Issue, c.IssuePending, number)
	}
}

// wantFailed checks that key still waits, its last create failed with a message holding msg.
func (e *syncEnv) wantFailed(t *testing.T, key, msg string, attempts int) core.SyncState {
	t.Helper()
	c := e.card(t, key)
	if c.Issue != nil || c.IssuePending == nil || c.IssuePending.Sync == nil || c.IssuePending.Sync.Attempts != attempts ||
		!strings.Contains(c.IssuePending.Sync.Error, msg) {
		t.Fatalf("%s: issue %+v, pending %+v; want %d failures with %q", key, c.Issue, c.IssuePending, attempts, msg)
	}
	return *c.IssuePending.Sync
}

// wantWaiting checks that key waits with no failure recorded.
func (e *syncEnv) wantWaiting(t *testing.T, key string) {
	t.Helper()
	if c := e.card(t, key); c.Issue != nil || c.IssuePending == nil || c.IssuePending.Sync != nil {
		t.Fatalf("%s: issue %+v, pending %+v; want it waiting", key, c.Issue, c.IssuePending)
	}
}

// TestCreatesThenSyncsTheIssue: a card filed under all gets one issue and links to it; its comment
// from before the link, and its end, then reach that issue.
func TestCreatesThenSyncsTheIssue(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	ctx := context.Background()
	c, err := e.st.CreateCard(ctx, core.NewCard{Repo: e.repo(t), Type: "task", Subject: "Fix @ada's crash",
		Summary: "See #3.", AC: []string{"it starts", "it stops"}}, apptest.Ada)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Comment(ctx, c.Key, "early", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.turn(t), "create Fix @"+zwj+"ada's crash", "comment #101 Comment by `ada` on card `"+c.Key+"`:\n\nearly")
	e.wantLinked(t, c.Key, 101)
	body := e.api.Created[0].Body
	want := "Card `" + c.Key + "` (task)\n\nSee #" + zwj + "3.\n\n## Acceptance criteria\n\n- it starts\n- it stops\n\n<!-- cardout:" + c.Key + ":"
	if !strings.HasPrefix(body, want) {
		t.Fatalf("body = %q\nwant it to start %q", body, want)
	}
	if key, _, ok := core.ParseIssueMarker(body); !ok || key != c.Key {
		t.Fatalf("no marker in %q", body)
	}
	wantCalls(t, e.turn(t))
	if _, err := e.st.CloseCard(ctx, c.Key, "Not needed.", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.turn(t), "open? #101",
		"comment #101 Card `"+c.Key+"` was closed as not planned by `ada`:\n\nNot needed.", "close #101 not_planned")
	wantCalls(t, e.turn(t))
	if c := e.card(t, e.plain); c.Issue != nil || c.IssuePending != nil {
		t.Fatalf("a card from before the mode got an issue: %+v, %+v", c.Issue, c.IssuePending)
	}
}

// TestCreatesNothingUnlessAll: off and linked create no issue, nor does a card still waiting once
// its repository leaves all.
func TestCreatesNothingUnlessAll(t *testing.T) {
	for _, mode := range []string{core.IssueSyncOff, core.IssueSyncLinked} {
		t.Run(mode, func(t *testing.T) {
			e := newCreateEnv(t, mode)
			key := e.file(t, "quiet")
			wantCalls(t, e.turn(t))
			if c := e.card(t, key); c.Issue != nil || c.IssuePending != nil {
				t.Fatalf("issue %+v, pending %+v", c.Issue, c.IssuePending)
			}
			e.setMode(t, core.IssueSyncAll)
			e.file(t, "waiting")
			due, err := e.st.IssueCreateDue(context.Background(), "", createPerRepo, createLimit)
			if err != nil || len(due) != 1 {
				t.Fatalf("due = %+v, %v", due, err)
			}
			e.setMode(t, mode)
			wantCalls(t, e.turn(t))
			e.sync.createRepo(context.Background(), e.repo(t), due) // listed just before the change
			wantCalls(t, e.api.Take())
		})
	}
}

// lateAPI makes the issue, but does not answer until the request's context ends.
type lateAPI struct{ *apptest.IssueAPI }

func (a lateAPI) CreateIssue(ctx context.Context, token, fullName, title, body string) (gitsrc.Issue, error) {
	_, _ = a.IssueAPI.CreateIssue(ctx, token, fullName, title, body)
	<-ctx.Done()
	return gitsrc.Issue{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
}

// TestLostAnswerLinksTheSameIssue: after a create whose answer was lost, or came too late, the retry
// finds the issue by its marker and makes no second one; look-alikes are not taken for it.
func TestLostAnswerLinksTheSameIssue(t *testing.T) {
	for name, msg := range map[string]string{"lost": "GitHub is unavailable", "late": "GitHub did not answer in time"} {
		t.Run(name, func(t *testing.T) {
			e := newCreateEnv(t, core.IssueSyncAll)
			key := e.file(t, "crash")
			if name == "late" {
				old := timeout
				timeout = 20 * time.Millisecond
				t.Cleanup(func() { timeout = old })
				e.sync.gh = lateAPI{e.api}
			}
			e.api.LoseCreate = true
			wantCalls(t, e.turn(t), "create crash")
			e.wantFailed(t, key, msg, 1)

			made := e.api.Created[0]
			alike := func(number int, body string, pull bool) gitsrc.Issue {
				is := made
				is.Number, is.Body, is.PullRequest = number, body, pull
				return is
			}
			e.api.Created = []gitsrc.Issue{
				alike(5, made.Body, true), // a pull request
				alike(6, core.IssueMarker(key, strings.Repeat("0", 32)), false), // another nonce
				alike(7, made.Body+"\n\nquoted", false),                         // not its last line
				alike(200, made.Body, false),                                    // a later copy
				made,
			}
			e.later(t)
			// a failed look makes no issue either, and is looked up again
			e.api.Fail = &gitsrc.ReadError{Reason: gitsrc.ReasonTooLarge}
			wantCalls(t, e.turn(t))
			e.wantFailed(t, key, "too many issues were opened", 2)
			e.api.Fail = nil
			e.later(t)
			wantCalls(t, e.turn(t), "list issues")
			e.wantLinked(t, key, 101)
		})
	}
}

// TestRetryCreatesWhatWasNotMade: a create that may have worked but did not is made after the look.
func TestRetryCreatesWhatWasNotMade(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	key := e.file(t, "crash")
	e.api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	wantCalls(t, e.turn(t), "create crash")
	e.api.FailCreate = nil
	e.later(t)
	wantCalls(t, e.turn(t), "list issues", "create crash")
	e.wantLinked(t, key, 101)
}

// drainAPI ends the sync's context once GitHub has made the issue.
type drainAPI struct {
	*apptest.IssueAPI
	drain func()
}

func (a drainAPI) CreateIssue(ctx context.Context, token, fullName, title, body string) (gitsrc.Issue, error) {
	is, err := a.IssueAPI.CreateIssue(ctx, token, fullName, title, body)
	a.drain()
	if ctx.Err() != nil {
		return gitsrc.Issue{}, ctx.Err()
	}
	return is, err
}

// TestDrainRecordsTheCreatedIssue: a drain during a create still links its issue, and starts no other.
func TestDrainRecordsTheCreatedIssue(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	first, second := e.file(t, "one"), e.file(t, "two")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.sync.gh = drainAPI{e.api, cancel}
	e.pass(ctx)
	wantCalls(t, e.api.Take(), "create one")
	e.wantLinked(t, first, 101)
	e.wantWaiting(t, second)
}

// createStore is a store that fails the calls of the creation pass named in fails.
type createStore struct {
	Store
	fails string
}

func (b createStore) err(call string) error {
	if strings.Contains(b.fails, call) {
		return errors.New("boom")
	}
	return nil
}

func (b createStore) IssueCreateDue(ctx context.Context, repo string, perRepo, limit int) ([]core.IssueCreate, error) {
	if err := b.err("due"); err != nil {
		return nil, err
	}
	return b.Store.IssueCreateDue(ctx, repo, perRepo, limit)
}

func (b createStore) GetCard(ctx context.Context, key string) (core.Card, error) {
	if err := b.err("card"); err != nil {
		return core.Card{}, err
	}
	return b.Store.GetCard(ctx, key)
}

func (b createStore) IssueCreating(ctx context.Context, key string) (bool, error) {
	if err := b.err("creating"); err != nil {
		return false, err
	}
	return b.Store.IssueCreating(ctx, key)
}

func (b createStore) IssueCreated(ctx context.Context, key string, is core.Issue) error {
	if err := b.err("created"); err != nil {
		return err
	}
	return b.Store.IssueCreated(ctx, key, is)
}

func (b createStore) IssueCreateFailed(ctx context.Context, key, msg string, next time.Time, maybe bool) error {
	if err := b.err("failed"); err != nil {
		return err
	}
	return b.Store.IssueCreateFailed(ctx, key, msg, next, maybe)
}

func (b createStore) IssueCreateHold(ctx context.Context, repo string, until time.Time, refused string) (int, error) {
	if err := b.err("hold"); err != nil {
		return 0, err
	}
	return b.Store.IssueCreateHold(ctx, repo, until, refused)
}

// TestCreateStoreFailures: each store failure of the pass is logged and makes no issue twice; an
// issue that could not be recorded is linked by the next turn.
func TestCreateStoreFailures(t *testing.T) {
	limited := &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited}
	for _, tc := range []struct {
		fails, log string
		fail       error
		calls      []string
	}{
		{"due", "list due cards", nil, nil},
		{"card", "not started", nil, nil},
		{"creating", "not started", nil, nil},
		{"created", "issue not recorded", nil, []string{"create crash"}},
		{"failed", "failure not recorded", &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}, []string{"create crash"}},
		{"hold", "hold not recorded", limited, []string{"create crash"}},
	} {
		t.Run(tc.fails, func(t *testing.T) {
			e := newCreateEnv(t, core.IssueSyncAll)
			key := e.file(t, "crash")
			logs := &apptest.LogBuf{}
			e.sync.logger = zerolog.New(logs)
			st := e.sync.st
			e.sync.st = createStore{Store: st, fails: tc.fails}
			e.api.FailCreate = tc.fail
			wantCalls(t, e.turn(t), tc.calls...)
			if !strings.Contains(logs.String(), "issue create: "+tc.log) {
				t.Fatalf("logs = %s", logs)
			}
			e.sync.st, e.api.FailCreate = st, nil
			if tc.fails == "created" {
				e.wantFailed(t, key, "could not be recorded", 1)
			}
			e.later(t)
			e.turn(t)
			e.wantLinked(t, key, 101)
			if len(e.api.Created) != 1 {
				t.Fatalf("issues made = %+v", e.api.Created)
			}
		})
	}
}

// TestRateLimitHoldsTheRepository: a rate limit, of a create or of the look before one, stops the
// repository until it ends, with no attempt counted on any card. A refused create made no issue, so
// nothing is looked for after it.
func TestRateLimitHoldsTheRepository(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	first, second := e.file(t, "one"), e.file(t, "two")
	e.api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited, Until: time.Now().Add(time.Hour)}
	wantCalls(t, e.turn(t), "create one")
	e.api.FailCreate = nil
	wantCalls(t, e.turn(t)) // held
	e.wantWaiting(t, first)
	e.wantWaiting(t, second)

	e.later(t)
	wantCalls(t, e.turn(t), "create one", "create two")
	e.wantLinked(t, first, 101)
	e.wantLinked(t, second, 102)

	third := e.file(t, "three")
	e.api.LoseCreate = true
	wantCalls(t, e.turn(t), "create three")
	e.api.LoseCreate = false
	e.later(t)
	e.api.Fail = &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited} // with no known end
	wantCalls(t, e.turn(t))
	e.api.Fail = nil
	wantCalls(t, e.turn(t)) // held for a minute
	e.wantFailed(t, third, "GitHub is unavailable", 1)
	e.later(t)
	wantCalls(t, e.turn(t), "list issues") // the held look still knows of the create
	e.wantLinked(t, third, 103)
}

// TestCreateFailures: what each failure says on the card, when it is tried again, and whether the
// issue may exist, so that the next attempt looks for it first.
func TestCreateFailures(t *testing.T) {
	for _, tc := range []struct {
		reason, msg string
		wait        time.Duration
		maybe       bool
	}{
		{gitsrc.ReasonNetwork, "GitHub is unavailable", time.Minute, true},
		{gitsrc.ReasonNotFound, "its issues are turned off", time.Hour, false},
		{gitsrc.ReasonUnsupported, "GitHub refused to create the issue; it is tried again once a day", 24 * time.Hour, false},
		{gitsrc.ReasonAuth, "GitHub refused the repository's token", time.Minute, false},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			e := newCreateEnv(t, core.IssueSyncAll)
			key := e.file(t, "crash")
			now := time.Now().Add(-48 * time.Hour)
			e.sync.now = func() time.Time { return now }
			e.api.FailCreate = &gitsrc.ReadError{Reason: tc.reason}
			wantCalls(t, e.turn(t), "create crash")
			if s := e.wantFailed(t, key, tc.msg, 1); s.NextAt != now.Add(tc.wait).UTC().Format(core.TimeLayout) {
				t.Fatalf("next at %s, want %v after %v", s.NextAt, tc.wait, now)
			}
			due, err := e.st.IssueCreateDue(context.Background(), "", 1, 1)
			if err != nil || len(due) != 1 || (due[0].TriedAt != nil) != tc.maybe {
				t.Fatalf("due = %+v, %v; want maybe created %v", due, err, tc.maybe)
			}
		})
	}
}

// TestAFailureStopsTheRepository: after any failure but the refusal of one card's issue GitHub is not
// asked again in the pass, and every listed card says why; of the creates left unanswered, it is the
// second in a row that stops it.
func TestAFailureStopsTheRepository(t *testing.T) {
	for _, reason := range []string{gitsrc.ReasonNetwork, gitsrc.ReasonAuth, gitsrc.ReasonNotFound} {
		t.Run(reason, func(t *testing.T) {
			e := newCreateEnv(t, core.IssueSyncAll)
			keys := []string{e.file(t, "one"), e.file(t, "two"), e.file(t, "three")}
			e.api.FailCreate = &gitsrc.ReadError{Reason: reason}
			calls := []string{"create one"}
			if reason == gitsrc.ReasonNetwork {
				calls = append(calls, "create two")
			}
			wantCalls(t, e.turn(t), calls...)
			for _, key := range keys {
				e.wantFailed(t, key, createMessage(e.api.FailCreate), 1)
			}
			e.later(t)
			if due := e.due(t); len(due) != 3 || due[2].TriedAt != nil {
				t.Fatalf("due = %+v, want the third card not tried", due)
			}
		})
	}
	t.Run(gitsrc.ReasonUnsupported, func(t *testing.T) {
		e := newCreateEnv(t, core.IssueSyncAll)
		e.file(t, "one")
		e.file(t, "two")
		e.api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported}
		wantCalls(t, e.turn(t), "create one", "create two")
	})
}

// lookAPI answers IssuesCreatedSince with look.
type lookAPI struct {
	*apptest.IssueAPI
	look func(context.Context) ([]gitsrc.Issue, error)
}

func (a lookAPI) IssuesCreatedSince(ctx context.Context, _, _ string, _ time.Time) ([]gitsrc.Issue, error) {
	return a.look(ctx)
}

// TestAFailingLookStopsNoOtherCard: a card whose issue cannot be looked for, however often it is
// tried, comes after the cards never tried.
func TestAFailingLookStopsNoOtherCard(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	stuck := e.file(t, "stuck")
	e.api.LoseCreate = true
	wantCalls(t, e.turn(t), "create stuck")
	e.api.LoseCreate = false
	other := e.file(t, "other")
	e.sync.gh = lookAPI{e.api, func(context.Context) ([]gitsrc.Issue, error) {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonTooLarge}
	}}
	e.later(t)
	wantCalls(t, e.turn(t), "create other")
	e.wantLinked(t, other, 102)
	e.wantFailed(t, stuck, "importing the repository's issues links it if it was", 2)
}

// refusingAPI never answers the create of one title usably, and makes no issue for it.
type refusingAPI struct {
	*apptest.IssueAPI
	title string
}

func (a refusingAPI) CreateIssue(ctx context.Context, token, fullName, title, body string) (gitsrc.Issue, error) {
	if title == a.title {
		return gitsrc.Issue{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	}
	return a.IssueAPI.CreateIssue(ctx, token, fullName, title, body)
}

// TestAnAlwaysFailingCardStopsNoOlderOne: a card whose create fails every time, and so was always
// tried last, does not keep an older card whose answer was lost from being linked.
func TestAnAlwaysFailingCardStopsNoOlderOne(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	older := e.file(t, "older")
	e.api.LoseCreate = true
	wantCalls(t, e.turn(t), "create older")
	e.api.LoseCreate = false
	bad := e.file(t, "bad")
	e.sync.gh = refusingAPI{e.api, "bad"}
	wantCalls(t, e.turn(t))
	e.wantFailed(t, bad, "GitHub is unavailable", 1)
	e.later(t)
	apptest.ExecAt(t, e.path, "UPDATE cards SET issue_tried_at = ? WHERE key = ?",
		time.Now().Add(-10*listLag).UTC().Format(core.TimeLayout), older)
	wantCalls(t, e.turn(t), "list issues", "list issues") // bad first, then older
	e.wantFailed(t, bad, "GitHub is unavailable", 2)
	e.wantLinked(t, older, 101)
}

// panicAPI panics on every create and comment.
type panicAPI struct{ *apptest.IssueAPI }

func (panicAPI) CreateIssue(context.Context, string, string, string, string) (gitsrc.Issue, error) {
	panic("boom")
}

func (panicAPI) CommentIssue(context.Context, string, string, int, string) error { panic("boom") }

// TestAPanicNamesItsLoop: a panic while a repository is worked on is logged under the loop it hit.
func TestAPanicNamesItsLoop(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	ctx := context.Background()
	e.file(t, "crash")
	if _, err := e.st.Comment(ctx, e.linked, "hello", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	e.sync.gh = panicAPI{e.api}
	for name, turn := range map[string]func(context.Context){"issue create": e.pass, "issue sync": e.sync.syncAll} {
		logs := &apptest.LogBuf{}
		e.sync.logger = zerolog.New(logs)
		turn(ctx)
		if !strings.Contains(logs.String(), "boom") || !strings.Contains(logs.String(), name) {
			t.Errorf("%s: logs = %s", name, logs)
		}
	}
}

// TestWaitsForALaggingList: a create whose outcome was not recorded, for a restart or a failing
// store, is not looked up while GitHub's list may still lack its issue, so no second one is made.
func TestWaitsForALaggingList(t *testing.T) {
	for name, fails := range map[string]string{"restart": "", "failed record": "created failed"} {
		t.Run(name, func(t *testing.T) {
			e := newCreateEnv(t, core.IssueSyncAll)
			ctx := context.Background()
			key := e.file(t, "crash")
			st := e.sync.st
			if fails == "" {
				// the server was killed between the create and its record
				if ok, err := st.IssueCreating(ctx, key); err != nil || !ok {
					t.Fatalf("IssueCreating = %v, %v", ok, err)
				}
				body := issueBody(e.card(t, key), e.due(t)[0].Nonce)
				if _, err := e.api.CreateIssue(ctx, apptest.OwnToken, "octo/issues", "crash", body); err != nil {
					t.Fatal(err)
				}
			} else {
				e.sync.st = createStore{Store: st, fails: fails}
				e.pass(ctx)
				e.sync.st = st
			}
			wantCalls(t, e.api.Take(), "create crash")
			lags := true
			e.sync.gh = lookAPI{e.api, func(ctx context.Context) ([]gitsrc.Issue, error) {
				if lags {
					return nil, nil
				}
				return e.api.IssuesCreatedSince(ctx, apptest.OwnToken, "octo/issues", time.Time{})
			}}
			wantCalls(t, e.turn(t))
			e.wantWaiting(t, key)
			if due := e.due(t); len(due) != 1 || due[0].TriedAt == nil {
				t.Fatalf("due = %+v, want the card still due", due)
			}
			lags = false
			now := time.Now().Add(listLag)
			e.sync.now = func() time.Time { return now }
			wantCalls(t, e.turn(t), "list issues")
			e.wantLinked(t, key, 101)
		})
	}
}

// TestDrainCutsALookShort: the end of the context ends a look for an issue, recording nothing.
func TestDrainCutsALookShort(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	key := e.file(t, "crash")
	e.api.LoseCreate = true
	wantCalls(t, e.turn(t), "create crash")
	e.later(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.sync.gh = lookAPI{e.api, func(ctx context.Context) ([]gitsrc.Issue, error) {
		cancel()
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Error("the drain did not reach the look")
		}
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	}}
	e.pass(ctx)
	wantCalls(t, e.api.Take())
	e.wantFailed(t, key, "GitHub is unavailable", 1)
	if due := e.due(t); len(due) != 1 || due[0].TriedAt == nil {
		t.Fatalf("due = %+v, want the look still due", due)
	}
}

// TestCreateNeedsAWritableGitHubRepo: without a token, or off github.com, every card says why.
func TestCreateNeedsAWritableGitHubRepo(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(*testing.T, *syncEnv)
		msg   string
	}{
		"no token": {func(t *testing.T, e *syncEnv) {
			if _, err := e.st.UpdateRepo(context.Background(), e.repo(t), core.RepoPatch{SetToken: true}); err != nil {
				t.Fatal(err)
			}
		}, "no GitHub token"},
		"elsewhere": {func(t *testing.T, e *syncEnv) {
			apptest.ExecAt(t, e.path, "UPDATE repos SET url = 'https://gitlab.com/octo/issues'")
		}, "not on github.com"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCreateEnv(t, core.IssueSyncAll)
			keys := []string{e.file(t, "one"), e.file(t, "two")}
			tc.setup(t, e)
			wantCalls(t, e.turn(t))
			for _, key := range keys {
				e.wantFailed(t, key, tc.msg, 1)
			}
		})
	}
}

// TestCreateOfAClosedRepo: a repository not approved records nothing, also when it was closed just
// after its cards were listed.
func TestCreateOfAClosedRepo(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	key := e.file(t, "crash")
	hash := e.repo(t)
	due, err := e.st.IssueCreateDue(context.Background(), "", 1, 1)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %+v, %v", due, err)
	}
	apptest.Review(t, e.path, hash, core.ReviewPending)
	wantCalls(t, e.turn(t))
	e.sync.createRepo(context.Background(), hash, due)
	wantCalls(t, e.api.Take())
	e.wantWaiting(t, key)
	apptest.Review(t, e.path, hash, core.ReviewApproved)
	wantCalls(t, e.turn(t), "create crash")
}

// TestCreateInAReadOnlyWorkspace: as its events, the issues of a read-only workspace's cards are written.
func TestCreateInAReadOnlyWorkspace(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	key := e.file(t, "crash")
	apptest.ExecAt(t, e.path, "UPDATE workspaces SET state = 'read_only'")
	wantCalls(t, e.turn(t), "create crash")
	e.wantLinked(t, key, 101)
}

// TestPacesCreates: creates of one repository are createGap apart, over turns too; the end of the
// context ends the wait, with nothing started.
func TestPacesCreates(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	const gap = 30 * time.Millisecond
	setGap(t, gap)
	e.file(t, "one")
	e.file(t, "two")
	start := time.Now()
	wantCalls(t, e.turn(t), "create one", "create two")
	e.file(t, "three")
	wantCalls(t, e.turn(t), "create three")
	if d := time.Since(start); d < 2*gap {
		t.Fatalf("three creates in %v, want at least %v", d, 2*gap)
	}
	createGap = time.Hour
	key := e.file(t, "four")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	e.pass(ctx)
	wantCalls(t, e.api.Take())
	e.wantWaiting(t, key)
	if due, err := e.st.IssueCreateDue(context.Background(), "", 1, 1); err != nil || len(due) != 1 || due[0].TriedAt != nil {
		t.Fatalf("due = %+v, %v; want no create started", due, err)
	}
}

// editAPI edits a card while GitHub creates the issue before its own.
type editAPI struct {
	*apptest.IssueAPI
	edit func()
}

func (a editAPI) CreateIssue(ctx context.Context, token, fullName, title, body string) (gitsrc.Issue, error) {
	if title == "one" {
		a.edit()
	}
	return a.IssueAPI.CreateIssue(ctx, token, fullName, title, body)
}

// TestCreatesFromTheCardAsItIsNow: a card edited after it was listed is created as edited.
func TestCreatesFromTheCardAsItIsNow(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	e.file(t, "one")
	key := e.file(t, "two")
	e.sync.gh = editAPI{e.api, func() {
		subject := "two, edited"
		if _, err := e.st.UpdateCard(context.Background(), key, core.CardPatch{Subject: &subject}, apptest.Ada); err != nil {
			t.Error(err)
		}
	}}
	wantCalls(t, e.turn(t), "create one", "create two, edited")
}

// TestCreatesTheLargestCard: a card at every text limit gets an issue GitHub takes, marker included.
func TestCreatesTheLargestCard(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	ac := slices.Repeat([]string{strings.Repeat("準", core.MaxACItem)}, core.MaxACItems)
	c, err := e.st.CreateCard(context.Background(), core.NewCard{Repo: e.repo(t), Type: "task",
		Subject: strings.Repeat("@a", core.MaxSubject/2), Summary: "```\n" + strings.Repeat("卡", core.MaxSummary-4), AC: ac}, apptest.Ada)
	if err != nil {
		t.Fatal(err)
	}
	e.turn(t)
	e.wantLinked(t, c.Key, 101)
	made := e.api.Created[0]
	if n := len([]rune(made.Title)); n > 256 {
		t.Errorf("title of %d runes", n)
	}
	if len(made.Body) > 65536 || strings.ContainsRune(made.Body, '\uFFFD') {
		t.Errorf("body of %d bytes, broken rune %v", len(made.Body), strings.ContainsRune(made.Body, '\uFFFD'))
	}
	head, _, _ := strings.Cut(made.Body, "\n\n<!-- cardout:")
	if !strings.HasSuffix(head, "卡…\n```\n\n_Cut: the full text is on the card._") {
		t.Errorf("body ends %q", made.Body[len(made.Body)-200:])
	}
	if key, _, ok := core.ParseIssueMarker(made.Body); !ok || key != c.Key {
		t.Error("the marker is gone")
	}
}

// runSync starts Run; it is stopped, and waited for, when the test ends.
func (e *syncEnv) runSync(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.sync.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

// waitCalls waits for n GitHub calls and returns them.
func (e *syncEnv) waitCalls(t *testing.T, n int) []string {
	t.Helper()
	var calls []string
	for deadline := time.Now().Add(20 * time.Second); len(calls) < n; {
		if time.Now().After(deadline) {
			t.Fatalf("%d calls, want %d: %q", len(calls), n, calls)
		}
		time.Sleep(5 * time.Millisecond)
		calls = append(calls, e.api.Take()...)
	}
	return calls
}

// TestRunCreatesEveryIssue: more cards than one pass takes all get an issue without waiting for a tick.
func TestRunCreatesEveryIssue(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	var want []string
	for i := range createPerRepo + 1 {
		e.file(t, fmt.Sprint("card ", i))
		want = append(want, fmt.Sprint("create card ", i))
	}
	e.runSync(t)
	wantCalls(t, e.waitCalls(t, len(want)), want...)
}

// stuckAPI tells stuck of each create and answers it once released.
type stuckAPI struct {
	*apptest.IssueAPI
	stuck, release chan struct{}
}

func (a stuckAPI) CreateIssue(ctx context.Context, token, fullName, title, body string) (gitsrc.Issue, error) {
	select {
	case a.stuck <- struct{}{}:
	default:
	}
	<-a.release
	return a.IssueAPI.CreateIssue(ctx, token, fullName, title, body)
}

// TestAStuckCreateHoldsUpNoComment: while GitHub does not answer a create, a comment still reaches
// its issue; the cards filed meanwhile get theirs afterwards without a tick.
func TestAStuckCreateHoldsUpNoComment(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	api := stuckAPI{e.api, make(chan struct{}, 1), make(chan struct{})}
	e.sync.gh = api
	e.file(t, "one")
	e.runSync(t)
	release := sync.OnceFunc(func() { close(api.release) })
	t.Cleanup(release) // before the wait for Run
	select {
	case <-api.stuck:
	case <-time.After(20 * time.Second):
		t.Fatal("no create started")
	}
	if _, err := e.st.Comment(context.Background(), e.linked, "hello", apptest.Ada); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, e.waitCalls(t, 1), "comment #4 Comment by `ada` on card `"+e.linked+"`:\n\nhello")
	e.file(t, "two")
	release()
	wantCalls(t, e.waitCalls(t, 2), "create one", "create two")
}
