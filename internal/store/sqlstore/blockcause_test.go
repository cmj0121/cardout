package sqlstore

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// wantCause fails unless c is blocked with cause, or, for cause "", is not blocked and has none.
func wantCause(t *testing.T, c core.Card, cause string) {
	t.Helper()
	if cause == "" {
		if c.BlockCause != nil {
			t.Fatalf("%s (%s) blockCause = %q, want null", c.Key, c.Status, *c.BlockCause)
		}
		return
	}
	if c.Status != "blocked" || c.BlockCause == nil || *c.BlockCause != cause {
		t.Fatalf("%s: status %s, blockCause %v, want blocked with %q", c.Key, c.Status, c.BlockCause, cause)
	}
}

func getCard(t *testing.T, s *SQL, key string) core.Card {
	t.Helper()
	c, err := s.GetCard(context.Background(), key)
	if err != nil {
		t.Fatalf("GetCard %s: %v", key, err)
	}
	return c
}

func TestBlockCauseNullByDefault(t *testing.T) {
	s := fixture(t)
	wantCause(t, getCard(t, s, ka(3)), "")
}

func TestBlockCauseRetryLimit(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nblocked:\n  max_retries: 2\n")
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	setStatus(t, s, ka(3), "verifying")
	c, err := s.FailVerify(ctx, ka(3), "first", claude)
	if err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, "")
	if _, err := s.SetStatus(ctx, ka(3), "verifying", "retry", claude); err != nil {
		t.Fatal(err)
	}
	if c, err = s.FailVerify(ctx, ka(3), "second", claude); err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, core.BlockRetryLimit)

	c, err = s.Unblock(ctx, ka(3), "processing", "go on", human)
	if err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, "")
}

func TestBlockCauseReviewLimit(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nblocked:\n  max_review_rounds: 1\n")
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	setStatus(t, s, ka(3), "verifying")
	c, err := s.RequestChanges(ctx, ka(3), "changes", claude)
	if err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, core.BlockReviewLimit)

	c, err = s.Unblock(ctx, ka(3), "closed", "not needed", human)
	if err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, "")
}

func TestBlockCauseMergeLimit(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nmerge_check:\n  limit: 1\n")
	passed(t, s, ka(3))
	clock.advance(time.Hour)
	res, err := s.MergeReport(ctx, repoA, nil, []string{ka(3)}, agentA)
	if err != nil || len(res.Blocked) != 1 {
		t.Fatalf("report = %+v, %v", res, err)
	}
	wantCause(t, getCard(t, s, ka(3)), core.BlockMergeLimit)
}

func TestBlockCauseMissingAC(t *testing.T) {
	s := fixture(t)
	queue(t, s, ka(3))
	wantCause(t, mustPick(t, s, ka(3), agentA), core.BlockMissingAC)
}

func TestBlockCauseBaseClosed(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	stack(t, s, ka(4), ka(3), human)
	if _, err := s.CloseCard(ctx, ka(3), "dropped", human); err != nil {
		t.Fatal(err)
	}
	wantCause(t, getCard(t, s, ka(4)), core.BlockBaseClosed)
	wantCause(t, getCard(t, s, ka(3)), "")
}

func TestBlockCauseUnknown(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	c, err := s.BlockCard(ctx, ka(3), "stuck", "", hold(t, s, ka(3), agentA))
	if err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, core.BlockUnknown)

	closed, err := s.CloseCard(ctx, ka(3), "dropped", human)
	if err != nil {
		t.Fatal(err)
	}
	wantCause(t, closed.Card, "")
}

// TestBlockCauseGoal: a blocked goal verification records unknown, and both ways out of it
// (an unblock, and a card filed beneath it) clear the cause.
func TestBlockCauseGoal(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(2))
	doneStory2(t, s)
	c, err := s.BlockCard(ctx, ka(2), "gaps", "", hold(t, s, ka(2), agentA))
	if err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, core.BlockUnknown)
	if c, err = s.Unblock(ctx, ka(2), "verifying", "verify again", human); err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, "")

	if _, err = s.BlockCard(ctx, ka(2), "gaps", "", hold(t, s, ka(2), agentA)); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "gap", Parent: new(ka(2))})
	c = getCard(t, s, ka(2))
	wantCause(t, c, "")
	var stored *string
	if err := s.db.QueryRow(s.q("SELECT block_cause FROM cards WHERE key = ?"), ka(2)).Scan(&stored); err != nil || stored != nil {
		t.Fatalf("stored block_cause = %v, %v", stored, err)
	}
}

func TestMigrationBlockCause(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg)
	addRepo(t, s, repoA, "cmj/cardout")
	mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "kept"})
	if _, err := s.db.Exec(s.q("UPDATE cards SET status = 'blocked', block_cause = 'unknown' WHERE key = ?"), ka(1)); err != nil {
		t.Fatal(err)
	}
	s.Close()

	if v, err := MigrateDownTo(ctx, cfg, 30); err != nil || v != 30 {
		t.Fatalf("MigrateDownTo = %d, %v", v, err)
	}
	db, _, err := connect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("SELECT block_cause FROM cards"); err == nil {
		t.Fatal("block_cause survived the down migration")
	}
	db.Close()

	s = openConfig(t, cfg)
	c := getCard(t, s, ka(1))
	if c.Subject != "kept" {
		t.Fatalf("card after down and up = %+v", c)
	}
	wantCause(t, c, core.BlockUnknown) // 00032 backfills the dropped cause
}

// TestBlockCauseAgent: an agent cause is recorded as given; a server cause or any other value
// is Invalid and leaves the card as it was.
func TestBlockCauseAgent(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	for _, cause := range []string{core.BlockRetryLimit, core.BlockMergeLimit, core.BlockReviewLimit, core.BlockMissingAC, core.BlockBaseClosed, core.BlockUnknown, "other"} {
		_, err := s.BlockCard(ctx, ka(3), "stuck", cause, claude)
		wantCode(t, err, core.Invalid)
	}
	if c := getCard(t, s, ka(3)); c.Status != "queued" || c.Pick == nil {
		t.Fatalf("after refused causes: %s, pick %v", c.Status, c.Pick)
	}
	c, err := s.BlockCard(ctx, ka(3), "which way?", core.BlockQuestion, claude)
	if err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, core.BlockQuestion)
}

// TestMigrationBackfillBlockCause: 00032 infers the cause of each blocked card without one from
// the event that last moved it to blocked, leaves every other card alone, and gives the same
// result when it runs again.
func TestMigrationBackfillBlockCause(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg)
	addRepo(t, s, repoA, "cmj/cardout")
	const at, later = "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z"
	type event struct{ at, actor, kind, text, to string }
	block := func(kind, text string) event { return event{later, "agent", kind, text, "blocked"} }
	cases := []struct {
		status, cause string // cause is the stored one before the migration
		events        []event
		want          string
	}{
		{"blocked", "", []event{block("fail", "tests still red")}, core.BlockRetryLimit},
		{"blocked", "", []event{block("block", "Not landed after 5 merge checks; see the PR")}, core.BlockMergeLimit},
		{"blocked", "", []event{block("block", "missing acceptance criteria")}, core.BlockMissingAC},
		{"blocked", "", []event{block("block", "Base CO-A87E66E8-1 was closed without merging; restack this card onto the default branch or close it")}, core.BlockBaseClosed},
		{"blocked", "", []event{block("block", "please split it"),
			{later, "system", "block", "Review round limit reached: changes requested 3 of 3 times (blocked.max_review_rounds); a human decides what happens next.", ""}}, core.BlockReviewLimit},
		{"blocked", "", []event{block("block", "need a decision")}, core.BlockUnknown},
		{"blocked", "", nil, core.BlockUnknown},
		// only the last move to blocked counts
		{"blocked", "", []event{{at, "agent", "fail", "red", "blocked"}, {at, "human", "status", "go on", "processing"}, block("block", "missing acceptance criteria")}, core.BlockMissingAC},
		// a review notice at another time is not this block's
		{"blocked", "", []event{{at, "system", "block", "Review round limit reached: changes requested 3 of 3 times", ""}, block("block", "stuck")}, core.BlockUnknown},
		{"blocked", core.BlockQuestion, []event{block("fail", "red")}, core.BlockQuestion},
		{"processing", "", []event{{at, "agent", "fail", "red", "blocked"}, {later, "human", "status", "go on", "processing"}}, ""},
		{"queued", "", nil, ""},
	}
	for i, c := range cases {
		key := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "card"}).Key
		if key != ka(i+1) {
			t.Fatalf("created %s, want %s", key, ka(i+1))
		}
		if _, err := s.db.Exec(s.q("UPDATE cards SET status = ?, block_cause = ? WHERE key = ?"), c.status, nullable(c.cause), key); err != nil {
			t.Fatal(err)
		}
		for _, e := range c.events {
			if _, err := s.db.Exec(s.q("INSERT INTO activity (card, at, actor_kind, actor_name, kind, text, from_status, to_status) VALUES (?, ?, ?, ?, ?, ?, ?, ?)"),
				key, e.at, e.actor, "x", e.kind, e.text, nil, nullable(e.to)); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.Close()

	for run := 1; run <= 2; run++ {
		if v, err := MigrateDownTo(ctx, cfg, 31); err != nil || v != 31 {
			t.Fatalf("run %d: MigrateDownTo = %d, %v", run, v, err)
		}
		s = openConfig(t, cfg)
		for i, c := range cases {
			got := getCard(t, s, ka(i+1))
			if got.Status != c.status {
				t.Fatalf("run %d: %s status = %s, want %s", run, got.Key, got.Status, c.status)
			}
			wantCause(t, got, c.want)
		}
		s.Close()
	}
}

// blockAs picks key as agentA, moves it to verifying and blocks it with cause.
func blockAs(t *testing.T, s *SQL, key, cause string) {
	t.Helper()
	giveAC(t, s, key)
	queue(t, s, key)
	claude := hold(t, s, key, agentA)
	setStatus(t, s, key, "verifying")
	c, err := s.BlockCard(context.Background(), key, "waits on a human", cause, claude)
	if err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, cause)
}

// TestBlockCauseRulesChangeMerges: a card blocked on a rules change is due on every merge check
// and counts none; once it lands it is merged and its cause cleared. A card blocked with any
// other cause is neither due nor merged.
func TestBlockCauseRulesChangeMerges(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	blockAs(t, s, ka(3), core.BlockRulesChange)
	blockAs(t, s, ka(4), core.BlockQuestion)

	due, _, err := s.MergeDue(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].Key != ka(3) {
		t.Fatalf("due = %v", due)
	}

	res, err := s.MergeCheck(ctx, repoA, core.MergeScan{Checked: []string{ka(3), ka(4)}}, core.System)
	if err != nil || len(res.Counted) != 0 || len(res.Merged) != 0 {
		t.Fatalf("not landed = %+v, %v", res, err)
	}
	if c := getCard(t, s, ka(3)); c.MergeChecks != 0 {
		t.Fatalf("checks counted = %d", c.MergeChecks)
	}
	wantCause(t, getCard(t, s, ka(3)), core.BlockRulesChange)

	base := strings.Repeat("a", 40)
	if err := s.SetVerifyBase(ctx, ka(3), &base); err != nil {
		t.Fatal(err)
	}
	stale := strings.Repeat("b", 40)
	res, err = s.MergeCheck(ctx, repoA, core.MergeScan{Landed: []core.Landing{{Key: ka(3), Base: &stale}}, Checked: []string{ka(3)}}, core.System)
	if err != nil || len(res.Merged) != 0 {
		t.Fatalf("stale base = %+v, %v", res, err)
	}
	wantCause(t, getCard(t, s, ka(3)), core.BlockRulesChange)

	res, err = s.MergeCheck(ctx, repoA, core.MergeScan{
		Landed:  []core.Landing{{Key: ka(3), Base: &base}, {Key: ka(4)}},
		Checked: []string{ka(3), ka(4)},
	}, core.System)
	if err != nil || !slices.Equal(res.Merged, []string{ka(3)}) || !slices.Contains(res.Skipped, ka(4)) {
		t.Fatalf("landed = %+v, %v", res, err)
	}
	c := getCard(t, s, ka(3))
	if c.Status != "merged" {
		t.Fatalf("status = %s", c.Status)
	}
	wantCause(t, c, "")
	wantCause(t, getCard(t, s, ka(4)), core.BlockQuestion)
}

// TestBoardBlockCauseRulesChange: export and import keep a card blocked on a rules change.
func TestBoardBlockCauseRulesChange(t *testing.T) {
	ctx := context.Background()
	src := fixture(t)
	blockAs(t, src, ka(3), core.BlockRulesChange)
	exported, err := src.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst := open(t)
	if _, err := dst.ImportBoard(ctx, exported, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	wantCause(t, getCard(t, dst, ka(3)), core.BlockRulesChange)
}
