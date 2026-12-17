package sqlstore

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// dueKeys returns the keys IssueSyncDue lists and each card's event kinds, in order.
func dueKeys(t *testing.T, s *SQL) ([]string, map[string][]string) {
	t.Helper()
	due, err := s.IssueSyncDue(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	kinds := map[string][]string{}
	for _, d := range due {
		out = append(out, d.Key)
		for i, e := range d.Events {
			if i > 0 && e.Seq <= d.Events[i-1].Seq {
				t.Fatalf("%s events out of order: %+v", d.Key, d.Events)
			}
			kinds[d.Key] = append(kinds[d.Key], e.Kind)
		}
	}
	return out, kinds
}

// lastSeq returns the seq of key's last pending event.
func lastSeq(t *testing.T, s *SQL, key string) int64 {
	t.Helper()
	due, err := s.IssueSyncDue(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range due {
		if d.Key == key {
			return d.Events[len(d.Events)-1].Seq
		}
	}
	t.Fatalf("%s is not due", key)
	return 0
}

func TestIssueSyncDueListsOnlyLinkedCardsPastTheirCursor(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	if got, _ := dueKeys(t, s); len(got) != 0 {
		t.Fatalf("due without linked cards = %v", got)
	}
	if _, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(3, "task", "one"), newIssue(4, "bug", "two")}, human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Comment(ctx, ka(3), "not linked", human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Comment(ctx, ka(9), "hello", human); err != nil {
		t.Fatal(err)
	}
	got, kinds := dueKeys(t, s)
	if !slices.Equal(got, []string{ka(10), ka(9)}) && !slices.Equal(got, []string{ka(9), ka(10)}) {
		t.Fatalf("due = %v, want the two linked cards", got)
	}
	if !slices.Equal(kinds[ka(9)], []string{"created", "comment"}) || !slices.Equal(kinds[ka(10)], []string{"created"}) {
		t.Fatalf("events = %v", kinds)
	}

	for _, k := range []string{ka(9), ka(10)} {
		if cleared, err := s.IssueSynced(ctx, k, lastSeq(t, s, k)); err != nil || cleared {
			t.Fatalf("IssueSynced(%s) = %v, %v", k, cleared, err)
		}
	}
	if got, _ := dueKeys(t, s); len(got) != 0 {
		t.Fatalf("due after syncing = %v", got)
	}
	if _, err := s.Comment(ctx, ka(9), "again", human); err != nil {
		t.Fatal(err)
	}
	if got, kinds := dueKeys(t, s); !slices.Equal(got, []string{ka(9)}) || !slices.Equal(kinds[ka(9)], []string{"comment"}) {
		t.Fatalf("due after a new comment = %v %v, want only the new comment", got, kinds)
	}
}

func TestIssueSyncedNeverMovesBack(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	if _, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(3, "task", "one")}, human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Comment(ctx, ka(9), "hello", human); err != nil {
		t.Fatal(err)
	}
	last := lastSeq(t, s, ka(9))
	if _, err := s.IssueSynced(ctx, ka(9), last); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IssueSynced(ctx, ka(9), last-1); err != nil {
		t.Fatal(err)
	}
	if got, _ := dueKeys(t, s); len(got) != 0 {
		t.Fatalf("cursor moved back: due = %v", got)
	}
	if _, err := s.IssueSynced(ctx, ka(99), 1); core.CodeOf(err) != core.NotFound {
		t.Fatalf("IssueSynced(unknown) = %v", err)
	}
	if err := s.IssueSyncFailed(ctx, ka(99), "x", time.Now()); core.CodeOf(err) != core.NotFound {
		t.Fatalf("IssueSyncFailed(unknown) = %v", err)
	}
}

func TestIssueSyncFailedWaitsAndShowsOnTheCard(t *testing.T) {
	ctx := context.Background()
	s, clock := fixtureClock(t)
	if _, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(3, "task", "one")}, human); err != nil {
		t.Fatal(err)
	}
	next := clock.now().Add(time.Hour)
	for range 2 {
		if err := s.IssueSyncFailed(ctx, ka(9), "  GitHub is unavailable ", next); err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.GetCard(ctx, ka(9))
	if err != nil {
		t.Fatal(err)
	}
	want := core.SyncState{Error: "GitHub is unavailable", Attempts: 2, NextAt: next.UTC().Format(core.TimeLayout)}
	if c.Issue == nil || c.Issue.Sync == nil || *c.Issue.Sync != want {
		t.Fatalf("issue = %+v, want sync %+v", c.Issue, want)
	}
	if got, _ := dueKeys(t, s); len(got) != 0 {
		t.Fatalf("due before the retry time = %v", got)
	}
	clock.advance(2 * time.Hour)
	due, err := s.IssueSyncDue(ctx, 50)
	if err != nil || len(due) != 1 || due[0].Attempts != 2 || due[0].Issue.Number != 3 || due[0].Repo != repoA {
		t.Fatalf("due after the retry time = %+v, %v", due, err)
	}
	if cleared, err := s.IssueSynced(ctx, ka(9), due[0].Events[0].Seq); err != nil || !cleared {
		t.Fatalf("IssueSynced = %v, %v; want the failure cleared", cleared, err)
	}
	if c, _ := s.GetCard(ctx, ka(9)); c.Issue.Sync != nil {
		t.Fatalf("sync after success = %+v", c.Issue.Sync)
	}
}

// TestIssueSyncDueLeavesOutClosedRepos: the cards of a repository that is not approved are not due,
// those of another are, and an approval makes them due at once.
func TestIssueSyncDueLeavesOutClosedRepos(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/other"})
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{repoA, r.Hash} {
		if _, err := s.ImportIssues(ctx, repo, []core.NewIssue{newIssue(3, "task", "one")}, human); err != nil {
			t.Fatal(err)
		}
	}
	const url = "https://github.com/o/a"
	setURL(t, s, repoA, url)
	for _, tc := range []struct {
		review string
		want   int
	}{{core.ReviewPending, 1}, {core.ReviewRejected, 1}, {core.ReviewApproved, 2}} {
		if tc.review == core.ReviewApproved {
			if _, _, err := s.DecideRepo(ctx, repoA, url, true, human); err != nil {
				t.Fatal(err)
			}
		} else {
			setReview(t, s, repoA, tc.review)
		}
		due, err := s.IssueSyncDue(ctx, 50)
		if err != nil || len(due) != tc.want || tc.want == 1 && due[0].Repo != r.Hash {
			t.Errorf("due while repoA is %s: %+v, %v", tc.review, due, err)
		}
	}
}

func TestIssueSyncDueBatches(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	if _, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(3, "task", "one"), newIssue(4, "task", "two"), newIssue(5, "task", "three")}, human); err != nil {
		t.Fatal(err)
	}
	if due, err := s.IssueSyncDue(ctx, 2); err != nil || len(due) != 2 {
		t.Fatalf("IssueSyncDue(2) = %d cards, %v", len(due), err)
	}
}

func TestImportBoardStartsTheIssueSyncAfterItsHistory(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	at := "2026-06-01T00:00:00.000Z"
	ada := core.Actor{Kind: "human", Name: "ada"}
	b := core.BoardFile{
		Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at,
		Repositories: []core.BoardRepo{{
			Hash: "00ABCDEF", Name: "linked", NextID: 2, ReadStatus: core.ReadUnknown,
			Cards: []core.BoardCard{{
				Key: "CO-00ABCDEF-1", ID: 1, Type: "task", Status: "initial", Subject: "linked",
				Summary: "", AC: []string{}, Rank: 1, CreatedAt: at, UpdatedAt: at,
				Issue: &core.Issue{Number: 7, URL: "https://github.com/cmj/linked/issues/7"},
				Activity: []core.Event{
					{At: at, Actor: ada, Kind: "created", Text: "Created task"},
					{At: at, Actor: ada, Kind: "comment", Text: "old news"},
				},
			}},
		}},
	}
	if _, err := s.ImportBoard(ctx, b, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	if got, _ := dueKeys(t, s); len(got) != 0 {
		t.Fatalf("imported history is due for sync: %v", got)
	}
}

func TestMigrationIssueSync(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	db, p := providerOn(t, Config{Driver: "sqlite", DSN: path})
	if _, err := p.UpTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	seed := []string{
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoA + "', 'a', 3)",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at, issue_number, issue_url) VALUES ('" + ka(1) + "', '" + repoA + "', 1, 'task', 'initial', 'linked', 0, 'a', 'b', 7, 'https://github.com/o/r/issues/7')",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at) VALUES ('" + ka(2) + "', '" + repoA + "', 2, 'task', 'initial', 'plain', 1, 'a', 'b')",
		"INSERT INTO activity (card, at, actor_kind, actor_name, kind, text) VALUES ('" + ka(1) + "', 'a', 'human', 'ada', 'created', 'x')",
		"INSERT INTO activity (card, at, actor_kind, actor_name, kind, text) VALUES ('" + ka(1) + "', 'a', 'human', 'ada', 'comment', 'old')",
		"INSERT INTO activity (card, at, actor_kind, actor_name, kind, text) VALUES ('" + ka(2) + "', 'a', 'human', 'ada', 'created', 'x')",
	}
	for _, q := range seed {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := p.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	got := dumpRows(t, db, "SELECT key, issue_sync_seq, issue_sync_error, issue_sync_attempts, issue_sync_at FROM cards ORDER BY key")
	want := []string{"[" + ka(1) + " 2 <nil> 0 <nil>]", "[" + ka(2) + " 0 <nil> 0 <nil>]"}
	if !slices.Equal(got, want) {
		t.Fatalf("cards after the migration = %v, want %v", got, want)
	}
	if _, err := p.DownTo(ctx, 8); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := db.Exec("SELECT issue_sync_seq FROM cards"); err == nil {
		t.Fatal("issue_sync_seq survived the down migration")
	}
}
