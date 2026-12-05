package store

import (
	"context"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
)

func stack(t *testing.T, s *SQL, key, base string, by Actor) Card {
	t.Helper()
	c, err := s.StackCard(context.Background(), key, &base, by)
	if err != nil {
		t.Fatalf("StackCard %s on %s: %v", key, base, err)
	}
	return c
}

func TestStackCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	c := stack(t, s, ka(4), ka(3), human)
	if c.StackedOn == nil || *c.StackedOn != ka(3) || last(c).Kind != "link" || last(c).Text != "Stacked on "+ka(3) {
		t.Fatalf("stacked = %v, last %+v", c.StackedOn, last(c))
	}
	n := len(c.Activity)
	if c = stack(t, s, ka(4), strings.ToLower(ka(3)), human); len(c.Activity) != n {
		t.Fatal("restacking on the same base logged an event")
	}
	c, err := s.StackCard(ctx, ka(4), nil, human)
	if err != nil || c.StackedOn != nil || last(c).Text != "Stack cleared" {
		t.Fatalf("clear = %v, %v, %+v", c.StackedOn, err, last(c))
	}

	giveAC(t, s, ka(5))
	queue(t, s, ka(5))
	_, err = s.StackCard(ctx, ka(5), new(ka(3)), agentA)
	wantCode(t, err, Forbidden)
	_, err = s.StackCard(ctx, ka(5), new(ka(3)), agentA)
	wantCode(t, err, Forbidden) // held, but without its pick token
	if c = stack(t, s, ka(5), ka(3), hold(t, s, ka(5), agentA)); last(c).Actor != agentA || c.Pick == nil {
		t.Fatalf("agent stack = %+v", c)
	}
}

func TestStackCardRejects(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	stack(t, s, ka(4), ka(3), human)
	stack(t, s, ka(5), ka(4), human)
	setStatus(t, s, ka(8), "closed")
	setStatus(t, s, ka(7), "merged")
	for _, tc := range []struct {
		key, base string
		code      Code
	}{
		{ka(3), ka(99), NotFound},
		{ka(3), kb(1), CrossRepo},
		{ka(3), ka(3), Invalid},
		{ka(3), ka(2), Invalid},   // a story
		{ka(3), ka(8), Invalid},   // closed
		{ka(3), ka(4), Invalid},   // 4 is on 3
		{ka(3), ka(5), Invalid},   // 5 is on 4 is on 3
		{ka(2), ka(3), Invalid},   // a story cannot be stacked
		{ka(7), ka(3), Forbidden}, // merged
		{ka(8), ka(3), Forbidden}, // closed
	} {
		_, err := s.StackCard(ctx, tc.key, &tc.base, human)
		if CodeOf(err) != tc.code {
			t.Fatalf("%s on %s: %v, want %s", tc.key, tc.base, err, tc.code)
		}
	}
	if c, _ := s.GetCard(ctx, ka(3)); c.StackedOn != nil {
		t.Fatalf("a rejected stack was stored: %v", *c.StackedOn)
	}
}

func TestMergeWaitsOnStackedBase(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nmerge_check:\n  interval: 10m\n  limit: 2\n")
	passed(t, s, ka(3))
	passed(t, s, ka(4))
	stack(t, s, ka(4), ka(3), human)

	for range 5 {
		due, _, err := s.MergeDue(ctx, repoA)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(keys(due), ka(4)) {
			t.Fatalf("stacked card is due: %v", keys(due))
		}
		res, err := s.MergeReport(ctx, repoA, nil, []string{ka(4)}, agentA)
		if err != nil || !slices.Equal(res.Skipped, []string{ka(4)}) {
			t.Fatalf("report = %+v, %v", res, err)
		}
		clock.advance(30 * time.Minute)
	}
	c, _ := s.GetCard(ctx, ka(4))
	if c.Status != "verifying" || c.MergeChecks != 0 {
		t.Fatalf("waiting card: status %s, checks %d", c.Status, c.MergeChecks)
	}

	// One counted check on the base, then it lands: the stacked card starts over.
	if _, err := s.db.Exec(s.q("UPDATE cards SET merge_checks = 1 WHERE key = ?"), ka(4)); err != nil {
		t.Fatal(err)
	}
	res, err := s.MergeReport(ctx, repoA, []string{ka(3)}, []string{ka(4)}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Merged, []string{ka(3)}) || !slices.Equal(res.Restarted, []string{ka(4)}) || len(res.Counted) != 0 {
		t.Fatalf("report = %+v", res)
	}
	c, _ = s.GetCard(ctx, ka(4))
	if c.MergeChecks != 0 || c.MergeDueAt == nil || last(c).Kind != "merge" || !strings.Contains(last(c).Text, "start over") {
		t.Fatalf("restarted card = checks %d, due %v, last %+v", c.MergeChecks, c.MergeDueAt, last(c))
	}
	due, _, _ := s.MergeDue(ctx, repoA)
	if !slices.Equal(keys(due), []string{ka(4)}) {
		t.Fatalf("due after the base merged = %v", keys(due))
	}

	// Closing a merged base leaves its stack alone.
	if _, err := s.CloseMerged(ctx, repoA, "tidy", human); err != nil {
		t.Fatal(err)
	}
	if c, _ = s.GetCard(ctx, ka(4)); c.Status != "verifying" {
		t.Fatalf("closing a merged base moved its stack to %s", c.Status)
	}
	res, err = s.MergeReport(ctx, repoA, nil, []string{ka(4)}, agentA)
	if err != nil || !slices.Equal(res.Counted, []string{ka(4)}) {
		t.Fatalf("report after close = %+v, %v", res, err)
	}
}

func TestClosedBaseBlocksStack(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	stack(t, s, ka(4), ka(3), human)
	stack(t, s, ka(5), ka(3), human)
	setPick(t, s, ka(5))
	setStatus(t, s, ka(5), "processing")
	closed, err := s.CloseCard(ctx, ka(3), "dropped", human)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(closed.StackedBlocked, []string{ka(4), ka(5)}) {
		t.Fatalf("stacked blocked = %v, want %v in rank order", closed.StackedBlocked, []string{ka(4), ka(5)})
	}
	for _, k := range []string{ka(4), ka(5)} {
		c, _ := s.GetCard(ctx, k)
		if c.Status != "blocked" || c.Pick != nil || last(c).Kind != "block" || !strings.Contains(last(c).Text, "Base "+ka(3)+" was closed") {
			t.Fatalf("%s = %s, pick %v, last %+v", k, c.Status, c.Pick, last(c))
		}
	}

	stack(t, s, ka(8), ka(7), human)
	setStatus(t, s, ka(7), "blocked")
	if _, err := s.Unblock(ctx, ka(7), "closed", "not needed", human); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.GetCard(ctx, ka(8)); c.Status != "blocked" {
		t.Fatalf("unblocking the base to closed left its stack %s", c.Status)
	}
}

func TestMigrationStackedOn(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	db, err := openSQLiteDB(filepath.Join(t.TempDir(), "cardout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fsys, err := fs.Sub(migrations, "migrations/sqlite")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, fsys, goose.WithGoMigrations(sqliteMigrations()...))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 10); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoA + "', 'a', 2)",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at) VALUES ('" + ka(1) + "', '" + repoA + "', 1, 'task', 'verifying', 'kept', 0, 'a', 'b')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const cols = "SELECT key, status, subject FROM cards"
	before := dumpRows(t, db, cols)
	if _, err := p.UpTo(ctx, 11); err != nil {
		t.Fatal(err)
	}
	if got := dumpRows(t, db, "SELECT stacked_on FROM cards"); !slices.Equal(got, []string{"[<nil>]"}) {
		t.Fatalf("stacked_on after up = %v", got)
	}
	if _, err := db.Exec("UPDATE cards SET stacked_on = 'x'"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 10); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := db.Exec("SELECT stacked_on FROM cards"); err == nil {
		t.Fatal("stacked_on survived the down migration")
	}
	if got := dumpRows(t, db, cols); !slices.Equal(got, before) {
		t.Fatalf("rows after down = %v, want %v", got, before)
	}
	if _, err := p.UpTo(ctx, 11); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
