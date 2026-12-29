package sqlstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// createDue returns the cards IssueCreateDue lists, at most 100 a repository.
func createDue(t *testing.T, s *SQL) []core.IssueCreate {
	t.Helper()
	due, err := s.IssueCreateDue(context.Background(), "", 100, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return due
}

func createKeys(due []core.IssueCreate) []string {
	out := []string{}
	for _, d := range due {
		out = append(out, d.Key)
	}
	return out
}

// createState is the columns of key the issue create writes.
func createState(t *testing.T, s *SQL, key string) string {
	t.Helper()
	return dumpRows(t, s.db, "SELECT issue_nonce IS NOT NULL, issue_tried_at, issue_number, issue_sync_error, issue_sync_attempts, issue_sync_at, issue_sync_seq FROM cards WHERE key = '"+key+"'")[0]
}

// waitingCard files a task in repoA while it is in mode all.
func waitingCard(t *testing.T, s *SQL, subject string) core.Card {
	t.Helper()
	c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: subject})
	if c.IssuePending == nil || c.IssuePending.Sync != nil || c.Issue != nil {
		t.Fatalf("filed under all: pending %+v, issue %+v", c.IssuePending, c.Issue)
	}
	return c
}

// markedIssue is an issue created at at with d's marker.
func markedIssue(n int, d core.IssueCreate, at time.Time) core.NewIssue {
	in := newIssue(n, "task", "marked")
	in.CreatedAt = at
	in.MarkerKey, in.MarkerNonce = d.Key, d.Nonce
	return in
}

// TestOnlyCardsFiledUnderAllWait: the cards CreateCard and the trees file in mode all wait for an
// issue; those filed before, in another mode, by a conversion or by an import do not.
func TestOnlyCardsFiledUnderAllWait(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	plain := core.NewCard{Repo: repoA, Type: "task", Subject: "plain", WantIssue: true}
	for _, mode := range []string{"", "linked", "off"} {
		if mode != "" {
			setMode(t, s, repoA, mode)
		}
		if c := mustCreate(t, s, plain); c.IssuePending != nil {
			t.Fatalf("mode %q: pending %+v", mode, c.IssuePending)
		}
	}
	setMode(t, s, repoA, "all")
	if due := createDue(t, s); len(due) != 0 {
		t.Fatalf("cards from before wait: %v", createKeys(due))
	}

	want := []string{waitingCard(t, s, "one").Key}
	node, err := s.CreateTree(ctx, repoA, nil, core.NewTree{Type: "story", Subject: "s", Children: []core.NewTree{{Type: "task", Subject: "t"}}}, human)
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, node.Card.Key, node.Children[0].Card.Key)
	if node.Card.IssuePending == nil || node.Children[0].Card.IssuePending == nil {
		t.Fatalf("tree = %+v, want both waiting", node)
	}
	if _, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(3, "task", "imported")}, human); err != nil {
		t.Fatal(err)
	}
	before, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConvertCard(ctx, node.Card.Key, core.Convert{Type: "epic", Mode: core.ModeWrap}, human); err != nil {
		t.Fatal(err)
	}
	after, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil || len(after) != len(before)+1 {
		t.Fatalf("the conversion filed %d cards, %v; want its wrapper", len(after)-len(before), err)
	}
	if got := mustCreate(t, s, core.NewCard{Repo: repoB, Type: "task", Subject: "other"}); got.IssuePending != nil {
		t.Fatal("a card of another repository waits")
	}

	due := createDue(t, s)
	if got := createKeys(due); !slices.Equal(got, want) {
		t.Fatalf("due = %v, want %v", got, want)
	}
	nonces := map[string]bool{}
	for _, d := range due {
		if _, _, ok := core.ParseIssueMarker(core.IssueMarker(d.Key, d.Nonce)); !ok || nonces[d.Nonce] {
			t.Errorf("%s nonce = %q", d.Key, d.Nonce)
		}
		nonces[d.Nonce] = true
		if d.Workspace != core.DefaultWorkspace || d.TriedAt != nil || d.Attempts != 0 || d.Repo != repoA {
			t.Errorf("due = %+v", d)
		}
	}

	// The API says a card waits, and nothing shows the nonce.
	board, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	card, err := json.Marshal(getCard(t, s, want[0]))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(card), `"issuePending":{}`) || !strings.Contains(string(card), `"issue":null`) {
		t.Errorf("card = %s", card)
	}
	file := boardJSON(t, board)
	if strings.Contains(file, "issuePending") {
		t.Error("the export names issuePending")
	}
	for n := range nonces {
		if strings.Contains(file, n) || strings.Contains(string(card), n) {
			t.Error("the nonce is exposed")
		}
	}

	// An import of that board leaves nothing waiting, whatever mode it is then put in.
	if _, err := s.ImportBoard(ctx, board, core.OnConflictReplace); err != nil {
		t.Fatal(err)
	}
	setMode(t, s, repoA, "all")
	if due := createDue(t, s); len(due) != 0 {
		t.Fatalf("imported cards wait: %v", createKeys(due))
	}
}

// TestImportWorkspaceLeavesNoWaitingCard: a workspace import of a board with waiting cards has none.
func TestImportWorkspaceLeavesNoWaitingCard(t *testing.T) {
	src := fixture(t)
	setMode(t, src, repoA, "all")
	c := waitingCard(t, src, "one")
	board, err := src.ExportBoard(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	acme := addWorkspace(t, s, "acme")
	ctx := store.InWorkspace(context.Background(), acme)
	if _, err := s.ImportWorkspace(ctx, acme, bytes.NewReader([]byte(boardJSON(t, board))), core.WorkspaceImport{}); err != nil {
		t.Fatal(err)
	}
	if got := createState(t, s, c.Key); got != "[false <nil> <nil> <nil> 0 <nil> 0]" && got != "[0 <nil> <nil> <nil> 0 <nil> 0]" {
		t.Fatalf("imported card = %s", got)
	}
}

func TestIssueCreateDueBounds(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	setURL(t, s, repoA, "https://github.com/o/a")
	for _, repo := range []string{repoA, repoB} {
		setMode(t, s, repo, "all")
		for range 11 {
			mustCreate(t, s, core.NewCard{Repo: repo, Type: "task", Subject: "x", Place: "top"})
		}
	}
	for _, tc := range []struct {
		perRepo, limit int
		want           []string
	}{
		{2, 10, []string{ka(9), kb(2), ka(10), kb(3)}}, // by id, not as text and not by rank
		{2, 3, []string{ka(9), kb(2), ka(10)}},
		{11, 2, []string{ka(9), kb(2)}}, // the limit shuts no repository out
		{1, 10, []string{ka(9), kb(2)}},
	} {
		due, err := s.IssueCreateDue(ctx, "", tc.perRepo, tc.limit)
		if got := createKeys(due); err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("IssueCreateDue(%d, %d) = %v, %v; want %v", tc.perRepo, tc.limit, got, err, tc.want)
		}
	}
	if due, err := s.IssueCreateDue(ctx, repoB, 2, 10); err != nil || !slices.Equal(createKeys(due), []string{kb(2), kb(3)}) {
		t.Errorf("due of repoB = %v, %v", createKeys(due), err)
	}
	setReview(t, s, repoA, core.ReviewPending)
	if due, err := s.IssueCreateDue(ctx, "", 1, 10); err != nil || !slices.Equal(createKeys(due), []string{kb(2)}) {
		t.Errorf("due while repoA is not approved = %v, %v", createKeys(due), err)
	}
	if ok, err := s.IssueCreating(ctx, ka(9)); err != nil || ok {
		t.Errorf("IssueCreating while not approved = %v, %v", ok, err)
	}
}

func TestIssueCreatedLinksOnce(t *testing.T) {
	ctx := context.Background()
	s, clock := fixtureClock(t)
	setMode(t, s, repoA, "all")
	key := waitingCard(t, s, "one").Key
	if _, err := s.Comment(ctx, key, "before the link", human); err != nil {
		t.Fatal(err)
	}
	from := clock.now()
	if ok, err := s.IssueCreating(ctx, key); err != nil || !ok {
		t.Fatalf("IssueCreating = %v, %v", ok, err)
	}
	until := clock.now()
	if due := createDue(t, s); len(due) != 1 || due[0].TriedAt == nil || due[0].TriedAt.Before(from) || due[0].TriedAt.After(until) {
		t.Fatalf("due after the start = %+v, want tried between %v and %v", due, from, until)
	}
	if err := s.IssueCreateFailed(ctx, key, "no answer", clock.now(), true); err != nil {
		t.Fatal(err)
	}
	if got, _ := dueKeys(t, s); len(got) != 0 {
		t.Fatalf("a waiting card is due for sync: %v", got)
	}
	if err := s.IssueCreated(ctx, key, newIssue(7, "", "").Issue); err != nil {
		t.Fatal(err)
	}
	c := getCard(t, s, key)
	if c.IssuePending != nil || c.Issue == nil || *c.Issue != newIssue(7, "", "").Issue {
		t.Fatalf("created: pending %+v, issue %+v", c.IssuePending, c.Issue)
	}
	if got, kinds := dueKeys(t, s); !slices.Equal(got, []string{key}) || !slices.Equal(kinds[key], []string{"created", "comment"}) {
		t.Fatalf("due for sync once linked = %v %v", got, kinds)
	}
	linked := createState(t, s, key)

	// Whatever a create under way still reports, the card stays as it is linked.
	if err := s.IssueCreated(ctx, key, newIssue(8, "", "").Issue); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.IssueCreating(ctx, key); err != nil || ok {
		t.Fatalf("IssueCreating once linked = %v, %v", ok, err)
	}
	if err := s.IssueCreateFailed(ctx, key, "late", clock.now(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IssueCreateHold(ctx, repoA, clock.now().Add(time.Hour), key); err != nil {
		t.Fatal(err)
	}
	if got := createState(t, s, key); got != linked {
		t.Fatalf("linked card = %s, want %s", got, linked)
	}
	setMode(t, s, repoA, "linked")
	if got := createState(t, s, key); got != linked {
		t.Fatalf("linked card after leaving all = %s, want %s", got, linked)
	}

	wantCode(t, s.IssueCreated(ctx, ka(99), newIssue(9, "", "").Issue), core.NotFound)
	wantCode(t, s.IssueCreated(ctx, key, core.Issue{Number: 9, URL: "javascript:alert(1)"}), core.Invalid)
	wantCode(t, s.IssueCreateFailed(ctx, ka(99), "x", clock.now(), false), core.NotFound)
	if ok, err := s.IssueCreating(ctx, ka(99)); err != nil || ok {
		t.Fatalf("IssueCreating(unknown) = %v, %v", ok, err)
	}
}

// TestIssueCreatedConflict: a number another card holds is refused, and the card stops waiting.
func TestIssueCreatedConflict(t *testing.T) {
	ctx := context.Background()
	s, clock := fixtureClock(t)
	if _, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(3, "task", "holder")}, human); err != nil {
		t.Fatal(err)
	}
	setMode(t, s, repoA, "all")
	key := waitingCard(t, s, "one").Key
	if _, err := s.IssueCreating(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := s.IssueCreateFailed(ctx, key, "x", clock.now(), true); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.IssueCreated(ctx, key, newIssue(3, "", "").Issue), core.Conflict)
	if c := getCard(t, s, key); c.IssuePending != nil || c.Issue != nil {
		t.Fatalf("refused: pending %+v, issue %+v", c.IssuePending, c.Issue)
	}
	if got, never := createState(t, s, key), createState(t, s, ka(1)); got != never {
		t.Fatalf("refused card = %s, want %s", got, never)
	}
	if c := getCard(t, s, ka(9)); c.Issue == nil || c.Issue.Number != 3 {
		t.Fatalf("holder = %+v", c.Issue)
	}
}

func TestIssueCreateFailedAndHold(t *testing.T) {
	ctx := context.Background()
	s, clock := fixtureClock(t)
	setMode(t, s, repoA, "all")
	a, b := waitingCard(t, s, "a").Key, waitingCard(t, s, "b").Key
	for _, maybe := range []bool{true, false} {
		if ok, err := s.IssueCreating(ctx, a); err != nil || !ok {
			t.Fatalf("IssueCreating = %v, %v", ok, err)
		}
		if err := s.IssueCreateFailed(ctx, a, " GitHub is unavailable ", clock.now(), maybe); err != nil {
			t.Fatal(err)
		}
		if due := createDue(t, s); len(due) != 2 || (due[0].TriedAt != nil) != maybe {
			t.Fatalf("maybe %v: due = %+v", maybe, due)
		}
	}
	next := clock.now().Add(2 * time.Hour)
	if err := s.IssueCreateFailed(ctx, a, "", next, false); err != nil {
		t.Fatal(err)
	}
	// A hold never brings a later try forward and counts nothing.
	hold := clock.now().Add(time.Hour)
	for _, want := range []int{1, 0} { // b alone is due earlier, and only once
		if n, err := s.IssueCreateHold(ctx, repoA, hold, ""); err != nil || n != want {
			t.Fatalf("held = %d, %v; want %d", n, err, want)
		}
	}
	want := core.SyncState{Error: "sync failed", Attempts: 3, NextAt: next.UTC().Format(core.TimeLayout)}
	if p := getCard(t, s, a).IssuePending; p == nil || p.Sync == nil || *p.Sync != want {
		t.Fatalf("pending = %+v, want sync %+v", p, want)
	}
	if p := getCard(t, s, b).IssuePending; p == nil || p.Sync != nil {
		t.Fatalf("held card = %+v, want no failure", p)
	}
	if due := createDue(t, s); len(due) != 0 {
		t.Fatalf("due while held = %v", createKeys(due))
	}
	clock.advance(time.Hour)
	if due := createDue(t, s); !slices.Equal(createKeys(due), []string{b}) || due[0].Attempts != 0 {
		t.Fatalf("due after the hold = %+v", due)
	}
	clock.advance(time.Hour)
	if due := createDue(t, s); !slices.Equal(createKeys(due), []string{a, b}) || due[0].Attempts != 3 {
		t.Fatalf("due after both = %+v", due)
	}
}

// TestIssueCreateHoldClearsTheRefusedCard: a hold forgets the started create of the refused card
// alone, and only within its repository.
func TestIssueCreateHoldClearsTheRefusedCard(t *testing.T) {
	ctx := context.Background()
	s, clock := fixtureClock(t)
	setMode(t, s, repoA, "all")
	a, b := waitingCard(t, s, "a").Key, waitingCard(t, s, "b").Key
	for _, key := range []string{a, b} {
		if ok, err := s.IssueCreating(ctx, key); err != nil || !ok {
			t.Fatalf("IssueCreating = %v, %v", ok, err)
		}
	}
	for _, tc := range []struct {
		repo, refused string
		aTried        bool
	}{{repoA, "", true}, {repoB, a, true}, {repoA, a, false}} {
		if _, err := s.IssueCreateHold(ctx, tc.repo, clock.now(), tc.refused); err != nil {
			t.Fatal(err)
		}
		due := createDue(t, s)
		if len(due) != 2 || (due[0].TriedAt != nil) != tc.aTried || due[1].TriedAt == nil {
			t.Fatalf("hold of %s refusing %q: due = %+v", tc.repo, tc.refused, due)
		}
	}
}

// TestLeavingAllDropsWaitingCards: leaving all stops every waiting card for good, but an issue
// created meanwhile is still linked.
func TestLeavingAllDropsWaitingCards(t *testing.T) {
	ctx := context.Background()
	for _, next := range []string{"linked", "off"} {
		t.Run(next, func(t *testing.T) {
			s, clock := fixtureClock(t)
			setMode(t, s, repoA, "all")
			setMode(t, s, repoB, "all")
			key := waitingCard(t, s, "one").Key
			other := mustCreate(t, s, core.NewCard{Repo: repoB, Type: "task", Subject: "other"}).Key
			if _, err := s.IssueCreating(ctx, key); err != nil {
				t.Fatal(err)
			}
			if err := s.IssueCreateFailed(ctx, key, "x", clock.now(), true); err != nil {
				t.Fatal(err)
			}
			setMode(t, s, repoA, "all")
			if due := createDue(t, s); len(due) != 2 {
				t.Fatalf("due after a sync that keeps all = %v", createKeys(due))
			}
			setMode(t, s, repoA, next)
			never := createState(t, s, ka(1))
			if got := createState(t, s, key); got != never {
				t.Fatalf("after leaving all = %s, want %s", got, never)
			}
			if ok, err := s.IssueCreating(ctx, key); err != nil || ok {
				t.Fatalf("IssueCreating after leaving all = %v, %v", ok, err)
			}
			if err := s.IssueCreateFailed(ctx, key, "late", clock.now(), true); err != nil {
				t.Fatal(err)
			}
			if got := createState(t, s, key); got != never {
				t.Fatalf("after a late failure = %s, want %s", got, never)
			}
			setMode(t, s, repoA, "all")
			if due := createDue(t, s); !slices.Equal(createKeys(due), []string{other}) {
				t.Fatalf("due once back in all = %v, want only %s", createKeys(due), other)
			}
			if err := s.IssueCreated(ctx, key, newIssue(7, "", "").Issue); err != nil {
				t.Fatal(err)
			}
			if c := getCard(t, s, key); c.Issue == nil || c.Issue.Number != 7 {
				t.Fatalf("issue = %+v, want #7", c.Issue)
			}
		})
	}
}

// TestImportLinksMarkedIssues: an issue created for a waiting card links to it instead of making a
// second card, a duplicate of it is skipped, and a marker that does not match makes an ordinary card.
func TestImportLinksMarkedIssues(t *testing.T) {
	ctx := context.Background()
	s, clock := fixtureClock(t)
	setMode(t, s, repoA, "all")
	setMode(t, s, repoB, "all")
	key, still := waitingCard(t, s, "one").Key, waitingCard(t, s, "two").Key
	mustCreate(t, s, core.NewCard{Repo: repoB, Type: "task", Subject: "other"})
	due := createDue(t, s)
	mine, theirs, two := due[0], due[1], due[2] // the first of each repository, then the second
	if _, err := s.IssueCreating(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := s.IssueCreateFailed(ctx, key, "no answer", clock.now().Add(time.Hour), true); err != nil {
		t.Fatal(err)
	}
	forged := two
	forged.Nonce = mine.Nonce
	now := clock.now()
	out, err := s.ImportIssues(ctx, repoA, []core.NewIssue{
		markedIssue(5, mine, now), markedIssue(6, mine, now), markedIssue(7, forged, now), markedIssue(8, theirs, now)}, human)
	if err != nil {
		t.Fatal(err)
	}
	if out.Skipped != 2 || !slices.Equal(out.Linked, []string{key}) || len(out.Imported) != 2 ||
		out.Imported[0].Issue.Number != 7 || out.Imported[1].Issue.Number != 8 {
		t.Fatalf("import = %+v", out)
	}
	c := getCard(t, s, key)
	if c.IssuePending != nil || c.Issue == nil || *c.Issue != newIssue(5, "", "").Issue {
		t.Fatalf("marked card: pending %+v, issue %+v", c.IssuePending, c.Issue)
	}
	if got := createKeys(createDue(t, s)); !slices.Equal(got, []string{still, theirs.Key}) {
		t.Fatalf("still waiting = %v", got)
	}
	// The create that made the issue records it only now.
	if err := s.IssueCreated(ctx, key, newIssue(5, "", "").Issue); err != nil {
		t.Fatal(err)
	}
	out, err = s.ImportIssues(ctx, repoA, []core.NewIssue{markedIssue(5, mine, now), markedIssue(6, mine, time.Time{})}, human)
	if err != nil || out.Skipped != 2 || len(out.Imported) != 0 || len(out.Linked) != 0 {
		t.Fatalf("import again = %+v, %v", out, err)
	}
}

// TestImportTrustsNoOlderMarker: a waiting card's marker counts only on an issue its last create may
// have made. On an older one, or while no create is under way, someone copied it: the issue is an
// ordinary one and the card goes on waiting.
func TestImportTrustsNoOlderMarker(t *testing.T) {
	ctx := context.Background()
	s, clock := fixtureClock(t)
	setMode(t, s, repoA, "all")
	key := waitingCard(t, s, "one").Key
	d := createDue(t, s)[0]
	n := 0
	imported := func(at time.Time) core.IssueImport {
		t.Helper()
		n++
		out, err := s.ImportIssues(ctx, repoA, []core.NewIssue{markedIssue(n, d, at)}, human)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ordinary := func(what string, at time.Time) {
		t.Helper()
		if out := imported(at); len(out.Imported) != 1 || out.Skipped != 0 || len(out.Linked) != 0 {
			t.Fatalf("%s: import = %+v, want an ordinary card", what, out)
		}
		if c := getCard(t, s, key); c.IssuePending == nil || c.Issue != nil {
			t.Fatalf("%s: issue %+v, pending %+v; want the card waiting", what, c.Issue, c.IssuePending)
		}
	}
	ordinary("no create started", clock.now())
	if _, err := s.IssueCreating(ctx, key); err != nil {
		t.Fatal(err)
	}
	tried := *createDue(t, s)[0].TriedAt
	ordinary("older", tried.Add(-core.IssueCreateMargin-time.Second))
	ordinary("of unknown age", time.Time{})
	if out := imported(tried.Add(-core.IssueCreateMargin)); !slices.Equal(out.Linked, []string{key}) || out.Skipped != 1 {
		t.Fatalf("within the margin: import = %+v, want it linked", out)
	}
	if out := imported(time.Time{}); out.Skipped != 1 || len(out.Imported) != 0 {
		t.Fatalf("marked for a linked card: import = %+v, want it skipped", out)
	}
}

func TestIssuesWaiting(t *testing.T) {
	ctx := context.Background()
	s, clock := fixtureClock(t)
	want := func(want int) {
		t.Helper()
		if n, err := s.IssuesWaiting(ctx); err != nil || n != want {
			t.Fatalf("waiting = %d, %v; want %d", n, err, want)
		}
	}
	want(0)
	setMode(t, s, repoA, "all")
	setMode(t, s, repoB, "all")
	key := waitingCard(t, s, "one").Key
	waitingCard(t, s, "two")
	mustCreate(t, s, core.NewCard{Repo: repoB, Type: "task", Subject: "other"})
	if err := s.IssueCreateFailed(ctx, key, "x", clock.now().Add(time.Hour), false); err != nil {
		t.Fatal(err)
	}
	want(3) // due or not
	if err := s.IssueCreated(ctx, key, newIssue(1, "", "").Issue); err != nil {
		t.Fatal(err)
	}
	want(2)
	setMode(t, s, repoB, "linked")
	want(1)
}

// TestWaitingCardsUseTheirIndex: finding and counting the waiting cards reads cards only through the
// index of them, so that a board with none reads none.
func TestWaitingCardsUseTheirIndex(t *testing.T) {
	s := fixture(t)
	setMode(t, s, repoA, "all")
	due := func(scope string) string {
		return strings.NewReplacer("place <= ?", "place <= 5", "<= ?", "<= '3'", "LIMIT ?", "LIMIT 10").Replace(issueCreateDue(scope))
	}
	for name, q := range map[string]string{
		"due":         due(""),
		"due of repo": due(" AND c.repo = '" + repoA + "'"),
		"count":       issuesWaiting,
	} {
		explain := "EXPLAIN QUERY PLAN " + q
		if s.d.name() == "postgres" {
			explain = "EXPLAIN " + q
		}
		tx, err := s.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		if s.d.name() == "postgres" {
			// a table this small is read faster whole: ask what the planner can do for a large one
			if _, err := tx.Exec("SET LOCAL enable_seqscan = off"); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := tx.Query(explain)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			cells := make([]any, len(cols))
			for i := range cells {
				cells[i] = new(any)
			}
			if err := rows.Scan(cells...); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, fmt.Sprint(*cells[len(cells)-1].(*any)))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		text := strings.Join(plan, "\n")
		if !strings.Contains(text, "cards_issue_waiting") || strings.Contains(text, "Seq Scan on cards") {
			t.Errorf("%s: plan does not use the index:\n%s", name, text)
		}
		for _, line := range plan {
			if (strings.HasPrefix(line, "SCAN c") || strings.HasPrefix(line, "SEARCH c ")) && !strings.Contains(line, "cards_issue_waiting") {
				t.Errorf("%s: plan reads cards by %q", name, line)
			}
		}
	}
}

// TestIssueCreatedRacesImport: whichever of a create's record, an import of its issue and a rules
// change comes first, the issue ends up on one card and none is left waiting.
func TestIssueCreatedRacesImport(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	for n := 1; n <= 10; n++ {
		setMode(t, s, repoA, "all")
		key := waitingCard(t, s, "one").Key
		due := createDue(t, s)
		if len(due) != 1 || due[0].Key != key {
			t.Fatalf("round %d: due = %v", n, createKeys(due))
		}
		if ok, err := s.IssueCreating(ctx, key); err != nil || !ok {
			t.Fatalf("IssueCreating = %v, %v", ok, err)
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			if err := s.IssueCreated(ctx, key, newIssue(n, "", "").Issue); err != nil && core.CodeOf(err) != core.Conflict {
				t.Errorf("IssueCreated: %v", err)
			}
		})
		wg.Go(func() {
			if _, err := s.ImportIssues(ctx, repoA, []core.NewIssue{markedIssue(n, due[0], time.Now())}, human); err != nil {
				t.Errorf("ImportIssues: %v", err)
			}
		})
		if n%2 == 0 {
			wg.Go(func() {
				if _, _, err := s.SyncRules(ctx, repoA, issueSyncYAML("linked"), core.SourceRemote, core.System); err != nil {
					t.Errorf("SyncRules: %v", err)
				}
			})
		}
		wg.Wait()
		cards, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
		if err != nil {
			t.Fatal(err)
		}
		var holders []string
		for _, c := range cards {
			if c.IssuePending != nil {
				t.Errorf("round %d: %s still waits", n, c.Key)
			}
			if c.Issue != nil && c.Issue.Number == n {
				holders = append(holders, c.Key)
			}
		}
		if len(holders) != 1 || n%2 == 1 && holders[0] != key {
			t.Fatalf("round %d: issue on %v, want one card (%s without a rules change)", n, holders, key)
		}
	}
}

// TestMigrationIssueCreate: version 44 goes down and up with cards waiting: they stop waiting and
// keep no failure, and every other card keeps its own.
func TestMigrationIssueCreate(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg)
	addRepo(t, s, repoA, "cmj/cardout")
	setMode(t, s, repoA, "all")
	waiting, linked := waitingCard(t, s, "waiting").Key, waitingCard(t, s, "linked").Key
	if err := s.IssueCreated(ctx, linked, newIssue(7, "", "").Issue); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IssueCreating(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	if err := s.IssueCreateFailed(ctx, waiting, "x", time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if err := s.IssueSyncFailed(ctx, linked, "kept", time.Now()); err != nil {
		t.Fatal(err)
	}
	setMode(t, s, repoA, "linked")
	plain := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "plain"}).Key
	setMode(t, s, repoA, "all")
	if err := s.IssueSyncFailed(ctx, plain, "kept", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if v, err := MigrateDownTo(ctx, cfg, 43); err != nil || v != 43 {
		t.Fatalf("MigrateDownTo = %d, %v", v, err)
	}
	db, _ := providerOn(t, cfg)
	for _, col := range []string{"issue_nonce", "issue_tried_at"} {
		if _, err := db.Exec("SELECT " + col + " FROM cards"); err == nil {
			t.Fatalf("%s survived the down migration", col)
		}
	}
	got := dumpRows(t, db, "SELECT issue_number, issue_sync_error, issue_sync_attempts FROM cards ORDER BY id")
	if want := []string{"[<nil> <nil> 0]", "[7 kept 1]", "[<nil> kept 1]"}; !slices.Equal(got, want) {
		t.Fatalf("cards after the down migration = %v, want %v", got, want)
	}

	s = openConfig(t, cfg)
	wantMode(t, s, repoA, "all")
	if c := getCard(t, s, waiting); c.IssuePending != nil || c.Issue != nil {
		t.Fatalf("after the upgrade: pending %+v, issue %+v", c.IssuePending, c.Issue)
	}
	if c := getCard(t, s, linked); c.Issue == nil || c.Issue.Number != 7 || c.Issue.Sync == nil {
		t.Fatalf("linked card after the upgrade = %+v", c.Issue)
	}
	if due := createDue(t, s); len(due) != 0 {
		t.Fatalf("due after the upgrade = %v", createKeys(due))
	}
}
