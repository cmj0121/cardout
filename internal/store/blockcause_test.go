package store

import (
	"context"
	"testing"
	"time"
)

// wantCause fails unless c is blocked with cause, or, for cause "", is not blocked and has none.
func wantCause(t *testing.T, c Card, cause string) {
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

func getCard(t *testing.T, s *SQL, key string) Card {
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
	wantCause(t, c, BlockRetryLimit)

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
	wantCause(t, c, BlockReviewLimit)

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
	wantCause(t, getCard(t, s, ka(3)), BlockMergeLimit)
}

func TestBlockCauseMissingAC(t *testing.T) {
	s := fixture(t)
	queue(t, s, ka(3))
	wantCause(t, mustPick(t, s, ka(3), agentA), BlockMissingAC)
}

func TestBlockCauseBaseClosed(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	stack(t, s, ka(4), ka(3), human)
	if _, err := s.CloseCard(ctx, ka(3), "dropped", human); err != nil {
		t.Fatal(err)
	}
	wantCause(t, getCard(t, s, ka(4)), BlockBaseClosed)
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
	wantCause(t, c, BlockUnknown)

	if c, err = s.CloseCard(ctx, ka(3), "dropped", human); err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, "")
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
	wantCause(t, c, BlockUnknown)
	if c, err = s.Unblock(ctx, ka(2), "verifying", "verify again", human); err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, "")

	if _, err = s.BlockCard(ctx, ka(2), "gaps", "", hold(t, s, ka(2), agentA)); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, s, NewCard{Repo: repoA, Type: "task", Subject: "gap", Parent: new(ka(2))})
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
	mustCreate(t, s, NewCard{Repo: repoA, Type: "task", Subject: "kept"})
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
	if c.Subject != "kept" || c.Status != "blocked" || c.BlockCause != nil {
		t.Fatalf("card after down and up = %+v", c)
	}
}

// TestBlockCauseAgent: an agent cause is recorded as given; a server cause or any other value
// is Invalid and leaves the card as it was.
func TestBlockCauseAgent(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	for _, cause := range []string{BlockRetryLimit, BlockMergeLimit, BlockReviewLimit, BlockMissingAC, BlockBaseClosed, BlockUnknown, "other"} {
		_, err := s.BlockCard(ctx, ka(3), "stuck", cause, claude)
		wantCode(t, err, Invalid)
	}
	if c := getCard(t, s, ka(3)); c.Status != "queued" || c.Pick == nil {
		t.Fatalf("after refused causes: %s, pick %v", c.Status, c.Pick)
	}
	c, err := s.BlockCard(ctx, ka(3), "which way?", BlockQuestion, claude)
	if err != nil {
		t.Fatal(err)
	}
	wantCause(t, c, BlockQuestion)
}
