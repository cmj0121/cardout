package issuesync

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/fairpool"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

// otherAPI passes the creates in github.com/octo/other on to those of octo/issues, held until release.
type otherAPI struct {
	*apptest.IssueAPI
	started chan<- struct{} // told of each create in octo/other, when set
	release <-chan struct{}
}

func (a otherAPI) CreateIssue(ctx context.Context, token, fullName, title, body string) (gitsrc.Issue, error) {
	if fullName == "octo/other" {
		if a.started != nil {
			a.started <- struct{}{}
		}
		<-a.release
		fullName = "octo/issues"
	}
	return a.IssueAPI.CreateIssue(ctx, token, fullName, title, body)
}

// addOther adds octo/other in mode all to workspace ws and files a card of each subject in it.
func (e *syncEnv) addOther(t *testing.T, ws int64, subjects ...string) (hash string, keys []string) {
	t.Helper()
	ctx := store.InWorkspace(context.Background(), ws)
	token := apptest.OwnToken
	repo, err := e.st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/other", Token: &token})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.SyncRules(ctx, repo.Hash, []byte("version: 1\ngithub:\n  issue_sync: all\n"), core.SourceRemote, core.System); err != nil {
		t.Fatal(err)
	}
	for _, s := range subjects {
		c, err := e.st.CreateCard(ctx, core.NewCard{Repo: repo.Hash, Type: "task", Subject: s}, apptest.Ada)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, c.Key)
	}
	return repo.Hash, keys
}

// queryAt is the text query q answers on the SQLite database at path.
func queryAt(t *testing.T, path, q string) (out string) {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow(q).Scan(&out); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return out
}

func setBudget(t *testing.T, minute, hour int) {
	old := createBudget
	createBudget = slices.Clone(old)
	createBudget[0].n, createBudget[1].n = minute, hour
	t.Cleanup(func() { createBudget = old })
}

// TestBudgetIsSharedByRepositories: the creates of two repositories writing with one token come out of
// one budget; a spent one holds each repository until a create may start again, counting no failure.
func TestBudgetIsSharedByRepositories(t *testing.T) {
	if createBudget[0].n != 30 || createBudget[0].window != time.Minute || createBudget[1].n != 300 || createBudget[1].window != time.Hour {
		t.Fatalf("budget = %+v", createBudget)
	}
	setBudget(t, 3, 5)
	e := newCreateEnv(t, core.IssueSyncAll)
	open := make(chan struct{})
	close(open)
	e.sync.gh = otherAPI{e.api, nil, open}
	var held atomic.Int32
	e.sync.obs.Create = func(result string) {
		if result == ResultHeld {
			held.Add(1)
		}
	}
	keys := []string{e.file(t, "a1"), e.file(t, "a2"), e.file(t, "a3")}
	_, others := e.addOther(t, core.DefaultWorkspace, "b1", "b2", "b3")
	keys = append(keys, others...)
	start := time.Now()
	now := start
	e.sync.now = func() time.Time { return now }

	if calls := e.turn(t); len(calls) != 3 {
		t.Fatalf("calls = %q, want 3 creates", calls)
	}
	if held.Load() == 0 {
		t.Error("no hold counted")
	}
	for _, key := range keys {
		if c := e.card(t, key); c.Issue == nil && (c.IssuePending == nil || c.IssuePending.Sync != nil) {
			t.Errorf("%s = %+v, want it waiting with no failure", key, c.IssuePending)
		}
	}
	wantHeldUntil := func(want time.Time) {
		t.Helper()
		if due := e.due(t); len(due) != 0 {
			t.Fatalf("due while the budget is spent = %+v", due)
		}
		if at := e.nextTry(t); at != want.UTC().Format(core.TimeLayout) {
			t.Fatalf("next try = %s, want %v", at, want)
		}
	}
	wantHeldUntil(start.Add(time.Minute))

	now = start.Add(59 * time.Second)
	e.later(t)
	wantCalls(t, e.turn(t))
	now = start.Add(time.Minute)
	e.later(t)
	if calls := e.turn(t); len(calls) != 2 { // the hour's five
		t.Fatalf("calls a minute later = %q, want 2 creates", calls)
	}
	wantHeldUntil(start.Add(time.Hour))
	now = start.Add(time.Hour)
	e.later(t)
	if calls := e.turn(t); len(calls) != 1 {
		t.Fatalf("calls an hour later = %q, want the last create", calls)
	}
	for _, key := range keys {
		if c := e.card(t, key); c.Issue == nil {
			t.Errorf("%s has no issue: %+v", key, c.IssuePending)
		}
	}
}

// nextTry is when the first waiting card is due.
func (e *syncEnv) nextTry(t *testing.T) string {
	t.Helper()
	return queryAt(t, e.path, "SELECT MIN(issue_sync_at) FROM cards WHERE issue_nonce IS NOT NULL AND issue_number IS NULL")
}

// TestBudgetFollowsTheInstallation: an installation has one budget whatever its token is now, and
// another credential one of its own.
func TestBudgetFollowsTheInstallation(t *testing.T) {
	setBudget(t, 2, 300)
	e := newSyncEnv(t)
	now := time.Now()
	e.sync.now = func() time.Time { return now }
	for i, tc := range []struct {
		target issueTarget
		spent  bool
	}{
		{issueTarget{installation: 7, token: "t1"}, false},
		{issueTarget{installation: 7, token: "t2"}, false},
		{issueTarget{installation: 7, token: "t3"}, true},
		{issueTarget{installation: 8, token: "t1"}, false},
		{issueTarget{token: "t1"}, false},
		{issueTarget{token: "t1"}, false},
		{issueTarget{token: "t1"}, true},
		{issueTarget{token: "t2"}, false},
	} {
		if err := e.sync.spend(tc.target); (err != nil) != tc.spent {
			t.Errorf("create %d: %v, want spent %v", i, err, tc.spent)
		}
	}
	for c := range e.sync.spent {
		if strings.Contains(fmt.Sprintf("%+v %s", c, c.token), "t1") {
			t.Errorf("a budget is kept under the token itself: %+v", c)
		}
	}
	now = now.Add(time.Hour)
	e.sync.pruneBudget()
	if err := e.sync.spend(issueTarget{token: "t1"}); err != nil || len(e.sync.spent) != 1 {
		t.Errorf("an hour later: %v, %d budgets kept", err, len(e.sync.spent))
	}
}

// TestLookupTrustsNoOlderMarker: an outsider's issue from before the create, with the card's marker
// copied into it later, is not taken for the card's, though its number is lower.
func TestLookupTrustsNoOlderMarker(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	key := e.file(t, "crash")
	e.api.LoseCreate = true
	wantCalls(t, e.turn(t), "create crash")
	e.api.LoseCreate = false
	mine := e.api.Created[0]
	outsider := mine
	outsider.Number, outsider.CreatedAt = 5, mine.CreatedAt.Add(-time.Hour)
	list := []gitsrc.Issue{outsider}
	e.sync.gh = lookAPI{e.api, func(context.Context) ([]gitsrc.Issue, error) { return list, nil }}
	e.later(t)
	list = append(list, mine)
	wantCalls(t, e.turn(t))
	e.wantLinked(t, key, 101)

	other := e.file(t, "other")
	e.api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	wantCalls(t, e.turn(t), "create other")
	e.api.FailCreate = nil
	outsider.Body = core.IssueMarker(other, e.nonce(t, other))
	list = []gitsrc.Issue{outsider}
	e.later(t)
	wantCalls(t, e.turn(t), "create other")
	e.wantLinked(t, other, 102)
}

// nonce is the nonce of the waiting card key.
func (e *syncEnv) nonce(t *testing.T, key string) string {
	t.Helper()
	return queryAt(t, e.path, "SELECT issue_nonce FROM cards WHERE key = '"+key+"'")
}

// TestASlowRepositoryDelaysNoOtherWorkspace: while GitHub does not answer the create of one
// workspace's repository, another workspace's cards filed since get their issues, and the end of Run
// waits for the slow create.
func TestASlowRepositoryDelaysNoOtherWorkspace(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	apptest.ExecAt(t, e.path, "INSERT INTO workspaces (id, slug, name, plan, created_at) VALUES (77, 'slow', 'slow', 'unlimited', 't')")
	started, hold := make(chan struct{}, 1), make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	e.sync.gh = otherAPI{e.api, started, hold}
	_, slow := e.addOther(t, 77, "slow")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.sync.Run(ctx); close(done) }()
	t.Cleanup(func() { release(); cancel(); <-done })
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("the slow create did not start")
	}
	for i := range 3 { // each needs a pass of its own
		key := e.file(t, fmt.Sprint("quick ", i))
		wantCalls(t, e.waitCalls(t, 1), fmt.Sprint("create quick ", i))
		for deadline := time.Now().Add(20 * time.Second); e.card(t, key).Issue == nil; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the quick card was not linked")
			}
		}
	}
	cancel()
	select {
	case <-done:
		t.Fatal("Run returned before its create ended")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	<-done
	if c := e.card(t, slow[0]); c.Issue == nil {
		t.Fatalf("the slow create was not recorded: %+v", c.IssuePending)
	}
}

// staleStore ends the creates under way between a pass's list of the due repositories and its answer.
type staleStore struct {
	Store
	end func()
}

func (s staleStore) IssueCreateDue(ctx context.Context, repo string, perRepo, limit int) ([]core.IssueCreate, error) {
	due, err := s.Store.IssueCreateDue(ctx, repo, perRepo, limit)
	if repo == "" {
		s.end()
	}
	return due, err
}

// TestAnOutdatedListMakesNoSecondIssue: a pass that listed a card while its create was under way, which
// then ended with its answer lost, looks for the issue instead of making a second one.
func TestAnOutdatedListMakesNoSecondIssue(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	key := e.file(t, "crash")
	e.api.LoseCreate = true
	api := stuckAPI{e.api, make(chan struct{}, 1), make(chan struct{})}
	e.sync.gh = api
	ctx := context.Background()
	e.sync.createAll(ctx)
	<-api.stuck
	st := e.sync.st
	e.sync.st = staleStore{st, func() {
		close(api.release)
		e.sync.makers.Wait()
		e.later(t)
	}}
	e.pass(ctx)
	wantCalls(t, e.api.Take(), "create crash", "list issues")
	e.wantLinked(t, key, 101)
}

// TestAQueuedRepositoryReadsItsCardsWhenItRuns: a repository whose job waits for a slot creates what is
// due when it runs, not what was when it was queued.
func TestAQueuedRepositoryReadsItsCardsWhenItRuns(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	e.sync.makers = fairpool.New(1)
	ctx := context.Background()
	holding, release := make(chan struct{}), make(chan struct{})
	e.sync.makers.Run(ctx, core.DefaultWorkspace, "other", false, func() { close(holding); <-release })
	<-holding
	one := e.file(t, "one")
	e.sync.createAll(ctx)
	if err := e.st.IssueCreated(ctx, one, core.Issue{Number: 9, URL: "https://github.com/octo/issues/issues/9"}); err != nil {
		t.Fatal(err)
	}
	two := e.file(t, "two")
	e.sync.createAll(ctx)
	close(release)
	e.sync.makers.Wait()
	wantCalls(t, e.api.Take(), "create two")
	e.wantLinked(t, two, 101)
	if len(e.sync.creates) != 0 {
		t.Fatal("a pass asked for with nothing left out")
	}
}

// settle runs passes for as long as something asks for one, as Run does, and returns the GitHub calls.
func (e *syncEnv) settle(t *testing.T) []string {
	t.Helper()
	for range 100 {
		e.pass(context.Background())
		select {
		case <-e.sync.creates:
		case <-e.sync.wake:
		default:
			return e.api.Take()
		}
	}
	t.Fatal("the passes do not end")
	return nil
}

// TestABusyRepositoryDoesNotSpin: however many passes find a repository running, one more is asked for,
// also while it keeps a due card that is too early to look for.
func TestABusyRepositoryDoesNotSpin(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	ctx := context.Background()
	early := e.file(t, "early")
	if ok, err := e.st.IssueCreating(ctx, early); err != nil || !ok {
		t.Fatalf("IssueCreating = %v, %v", ok, err)
	}
	e.file(t, "one")
	api := stuckAPI{e.api, make(chan struct{}, 1), make(chan struct{})}
	e.sync.gh = api
	e.sync.createAll(ctx)
	<-api.stuck
	for range 5 {
		e.sync.createAll(ctx)
	}
	close(api.release)
	e.sync.makers.Wait()
	passes := 0
	for ; len(e.sync.creates) > 0 && passes < 10; passes++ {
		<-e.sync.creates
		e.pass(ctx)
	}
	if passes != 1 {
		t.Fatalf("%d more passes, want 1", passes)
	}
	wantCalls(t, e.api.Take(), "create one")
	e.wantWaiting(t, early)
}

// TestAStoppedRepositoryIsHeld: with many cards waiting, a repository GitHub refuses costs one refused
// create a try, the tries ever further apart up to an hour, and is whole again within an hour of the
// cause being fixed.
func TestAStoppedRepositoryIsHeld(t *testing.T) {
	const cards = 40
	for reason, waits := range map[string][]time.Duration{
		gitsrc.ReasonAuth: {time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute,
			32 * time.Minute, time.Hour, time.Hour},
		gitsrc.ReasonNotFound: {time.Hour, time.Hour, time.Hour},
	} {
		t.Run(reason, func(t *testing.T) {
			e := newCreateEnv(t, core.IssueSyncAll)
			var keys []string
			for i := range cards {
				keys = append(keys, e.file(t, fmt.Sprint("card ", i)))
			}
			now := time.Now().Add(time.Hour) // past the store's clock, so that a hold is over only by reach
			e.sync.now = func() time.Time { return now }
			// reach makes at the time it is: what was held until then is due.
			reach := func(at time.Time) {
				t.Helper()
				now = at
				apptest.ExecAt(t, e.path, "UPDATE cards SET issue_sync_at = NULL WHERE issue_sync_at <= ?", at.UTC().Format(core.TimeLayout))
			}
			logs := &apptest.LogBuf{}
			e.sync.logger = zerolog.New(logs).Level(zerolog.WarnLevel)
			e.api.FailCreate = &gitsrc.ReadError{Reason: reason}
			for i, wait := range waits {
				if calls := e.settle(t); len(calls) != 1 {
					t.Fatalf("try %d: calls = %q, want one refused create", i+1, calls)
				}
				if i == 0 && !strings.Contains(logs.String(), fmt.Sprintf(`"cards":%d,`, cards)) {
					t.Errorf("log = %s, want all %d cards", logs, cards)
				}
				next := now.Add(wait)
				if at := e.nextTry(t); at != next.UTC().Format(core.TimeLayout) {
					t.Fatalf("try %d: the next is at %s, want %v", i+1, at, next)
				}
				reach(next.Add(-time.Second))
				wantCalls(t, e.settle(t))
				reach(next)
			}
			e.api.FailCreate = nil
			fixed := now
			created := 0
			for now.Sub(fixed) < time.Hour {
				created += len(e.settle(t))
				reach(now.Add(time.Minute))
			}
			if created != cards {
				t.Errorf("%d creates once fixed, want %d", created, cards)
			}
			for _, key := range keys {
				if c := e.card(t, key); c.Issue == nil {
					t.Errorf("%s has no issue: %+v", key, c.IssuePending)
				}
			}
		})
	}
}

// TestACardTooFarBackHoldsNoOther: a card whose look for its issue has too much to go through, or runs
// out of time, puts off no card behind it; a look GitHub refuses, or that the network fails, does.
func TestACardTooFarBackHoldsNoOther(t *testing.T) {
	refused := func(reason string) func(context.Context) ([]gitsrc.Issue, error) {
		return func(context.Context) ([]gitsrc.Issue, error) { return nil, &gitsrc.ReadError{Reason: reason} }
	}
	const others = 2 * createPerRepo
	for name, tc := range map[string]struct {
		look    func(context.Context) ([]gitsrc.Issue, error)
		msg     string
		creates int
	}{
		"too large": {refused(gitsrc.ReasonTooLarge), "too many issues", others},
		"timeout": {func(ctx context.Context) ([]gitsrc.Issue, error) {
			<-ctx.Done()
			return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
		}, "GitHub did not answer in time", others},
		// the cards listed with it go first
		"network":   {refused(gitsrc.ReasonNetwork), "GitHub is unavailable", createPerRepo - 1},
		"auth":      {refused(gitsrc.ReasonAuth), "GitHub refused the repository's token", createPerRepo - 1},
		"not found": {refused(gitsrc.ReasonNotFound), "GitHub cannot find the repository", createPerRepo - 1},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCreateEnv(t, core.IssueSyncAll)
			stuck := e.file(t, "stuck")
			e.api.LoseCreate = true
			wantCalls(t, e.turn(t), "create stuck")
			e.api.LoseCreate = false
			for i := range others {
				e.file(t, fmt.Sprint("other ", i))
			}
			if name == "timeout" {
				old := timeout
				timeout = 20 * time.Millisecond
				t.Cleanup(func() { timeout = old })
			}
			e.sync.gh = lookAPI{e.api, tc.look}
			e.later(t)
			if calls := e.settle(t); len(calls) != tc.creates {
				t.Fatalf("calls = %q, want %d creates", calls, tc.creates)
			}
			e.wantFailed(t, stuck, tc.msg, 2)
		})
	}
}

// TestTimedOutCreatesHoldTheRepository: when GitHub answers no create in time, the second one stops the
// repository and holds its other waiting cards, listed or not.
func TestTimedOutCreatesHoldTheRepository(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	old := timeout
	timeout = time.Millisecond
	t.Cleanup(func() { timeout = old })
	e.sync.gh = lateAPI{e.api}
	var keys []string
	for i := range 3 * createPerRepo {
		keys = append(keys, e.file(t, fmt.Sprint("card ", i)))
	}
	wantCalls(t, e.settle(t), "create card 0", "create card 1")
	if due := e.due(t); len(due) != 0 {
		t.Fatalf("due = %+v, want every card held", due)
	}
	for i, key := range keys {
		if i < createPerRepo {
			e.wantFailed(t, key, "GitHub did not answer in time", 1)
		} else {
			e.wantWaiting(t, key)
		}
	}
}

// TestABusyRepositoryAsksForAnotherPass: a pass that finds a repository running loses nothing: another
// one is asked for when it is done, and none while there is nothing left out.
func TestABusyRepositoryAsksForAnotherPass(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	e.file(t, "one")
	api := stuckAPI{e.api, make(chan struct{}, 1), make(chan struct{})}
	e.sync.gh = api
	ctx := context.Background()
	e.sync.createAll(ctx)
	<-api.stuck
	e.file(t, "two")
	e.sync.createAll(ctx)
	if len(e.sync.creates) != 0 {
		t.Fatal("a pass asked for while the repository is still busy")
	}
	close(api.release)
	e.sync.makers.Wait()
	if len(e.sync.creates) != 1 {
		t.Fatal("no pass asked for once the repository was done")
	}
	<-e.sync.creates
	e.pass(ctx)
	wantCalls(t, e.api.Take(), "create one", "create two")
	if len(e.sync.creates) != 0 {
		t.Fatal("a pass asked for with nothing left out")
	}
}

// TestObserverHearsOfCreates: each result is counted, and the waiting cards once a pass.
func TestObserverHearsOfCreates(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	var got []string
	WithObserver(Observer{
		Create:  func(result string) { got = append(got, result) },
		Waiting: func(n int) { got = append(got, fmt.Sprint(n)) },
	})(e.sync)
	step := func(want ...string) {
		t.Helper()
		got = nil
		e.later(t)
		due := e.due(t)
		if len(due) > 0 {
			e.sync.createRepo(context.Background(), due[0].Repo, due)
		}
		e.sync.countWaiting(context.Background())
		if !slices.Equal(got, want) {
			t.Fatalf("heard %q, want %q", got, want)
		}
	}
	step("0")
	e.file(t, "one")
	step(ResultCreated, "0")
	e.file(t, "two")
	e.api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited}
	step(ResultHeld, "1")
	e.api.FailCreate = nil
	e.api.LoseCreate = true
	step(ResultFailed, "1")
	step(ResultFound, "0")
}

// logLine is one JSON log line.
type logLine struct {
	Level, Repo, Reason, Message, Card string
	Cards                              int
	NextTry                            time.Time `json:"next_try"`
}

// TestStoppedRepositoryIsLoggedOnce: a failure that stops a repository is one warning an hour and reason,
// with how many cards it hit and the next try; what each card met is debug, and no line tells a card's
// text, nonce or token.
func TestStoppedRepositoryIsLoggedOnce(t *testing.T) {
	e := newCreateEnv(t, core.IssueSyncAll)
	var nonces []string
	for i := range 3 {
		nonces = append(nonces, e.nonce(t, e.file(t, fmt.Sprint("private ", i))))
	}
	hash := e.repo(t)
	logs := &apptest.LogBuf{}
	e.sync.logger = zerolog.New(logs)
	start := time.Now().Truncate(time.Second)
	now := start
	e.sync.now = func() time.Time { return now }
	warnings := func() (warned []logLine) {
		t.Helper()
		seen := len(logs.String())
		e.later(t)
		e.turn(t)
		debug := 0
		for line := range strings.Lines(logs.String()[seen:]) {
			var l logLine
			if err := json.Unmarshal([]byte(line), &l); err != nil {
				t.Fatal(err)
			}
			switch {
			case l.Level != "debug":
				warned = append(warned, l)
			case l.Card != "":
				debug++
			}
		}
		if debug == 0 && e.api.FailCreate != nil && !strings.Contains(fmt.Sprint(e.api.FailCreate), "rate") {
			t.Fatalf("no card's failure in the debug log: %s", logs)
		}
		return warned
	}
	want := func(reason string, cards int, next time.Time) {
		t.Helper()
		got := warnings()
		if len(got) != 1 || got[0].Level != "warn" || got[0].Repo != hash || got[0].Reason != reason || got[0].Cards != cards ||
			got[0].Card != "" || !got[0].NextTry.Equal(next) {
			t.Fatalf("warnings = %+v, want one: %s, %d cards, next at %v", got, reason, cards, next)
		}
	}
	quiet := func() {
		t.Helper()
		if got := warnings(); len(got) != 0 {
			t.Fatalf("warned again: %+v", got)
		}
	}
	e.api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	want(gitsrc.ReasonAuth, 3, now.Add(time.Minute))
	quiet()
	e.api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited, Until: now.Add(time.Hour)}
	want(gitsrc.ReasonRateLimited, 3, now.Add(time.Hour))
	quiet()
	e.api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported} // each card's own: the pass goes on
	quiet()
	now = start.Add(warnEvery)
	e.api.FailCreate = &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	if got := warnings(); len(got) != 1 {
		t.Fatalf("warnings an hour later = %+v, want one", got)
	}
	for _, secret := range append(nonces, "private", apptest.OwnToken) {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("the log tells %q", secret)
		}
	}
}
