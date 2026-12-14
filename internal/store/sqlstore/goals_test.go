package sqlstore

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/migrations"
)

// doneStory2 ends story 2's children with one merged: 3 and 4 merged, 5 closed.
func doneStory2(t *testing.T, s *SQL) {
	t.Helper()
	setStatus(t, s, ka(3), "merged")
	setStatus(t, s, ka(4), "merged")
	setStatus(t, s, ka(5), "closed")
}

func statusOf(t *testing.T, s *SQL, key string) string {
	t.Helper()
	c, err := s.GetCard(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return c.Status
}

func TestGoalVerifyingWhenChildrenEnd(t *testing.T) {
	s := fixture(t)
	doneStory2(t, s)
	if st := statusOf(t, s, ka(2)); st != "verifying" {
		t.Fatalf("story of ended children = %s, want verifying", st)
	}
	setStatus(t, s, ka(7), "merged")
	setStatus(t, s, ka(8), "merged")
	if st := statusOf(t, s, ka(1)); st != "queued" {
		t.Fatalf("epic of verifying stories = %s, want queued until they end", st)
	}
	setStatus(t, s, ka(2), "merged")
	if st := statusOf(t, s, ka(1)); st != "queued" {
		t.Fatalf("epic with one story verifying = %s, want queued", st)
	}
	setStatus(t, s, ka(6), "closed")
	if st := statusOf(t, s, ka(1)); st != "verifying" {
		t.Fatalf("epic of ended stories = %s, want verifying", st)
	}
	for _, k := range []string{ka(3), ka(4), ka(5)} {
		setStatus(t, s, k, "closed")
	}
	setStatus(t, s, ka(2), "initial")
	if st := statusOf(t, s, ka(2)); st != "closed" {
		t.Fatalf("story of closed children = %s, want closed", st)
	}
}

func TestGoalPickOnlyWhileVerifying(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(2))
	queue(t, s, ka(3))
	if st := statusOf(t, s, ka(2)); st != "queued" {
		t.Fatalf("story = %s", st)
	}
	_, err := s.PickCard(ctx, ka(2), nil, agentA)
	wantCode(t, err, core.Forbidden)
	doneStory2(t, s)
	c := mustPick(t, s, ka(2), agentA)
	if c.Status != "verifying" || c.Pick == nil || c.PickToken == "" {
		t.Fatalf("picked story = %+v", c)
	}
	_, err = s.PickCard(ctx, ka(2), nil, agentB)
	wantCode(t, err, core.Conflict)
	// The epic is still in progress: story 6 and task 8 have not ended.
	_, err = s.PickCard(ctx, ka(1), nil, agentB)
	wantCode(t, err, core.Forbidden)

	s2 := fixture(t)
	doneStory2(t, s2)
	setStatus(t, s2, ka(2), "blocked")
	_, err = s2.PickCard(ctx, ka(2), nil, agentA)
	wantCode(t, err, core.Forbidden)
	setStatus(t, s2, ka(2), "merged")
	_, err = s2.PickCard(ctx, ka(2), nil, agentA)
	wantCode(t, err, core.Forbidden)
}

func TestGoalPickWithoutACBlocks(t *testing.T) {
	s := fixture(t)
	doneStory2(t, s)
	c, err := s.PickCard(context.Background(), ka(2), nil, agentA)
	if err != nil || c.Status != "blocked" || c.Pick != nil || last(c).Text != "missing acceptance criteria" {
		t.Fatalf("pick of a story without AC = %+v, %v", c, err)
	}
}

func TestGoalPass(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(2))
	doneStory2(t, s)
	claude := hold(t, s, ka(2), agentA)
	_, err := s.SetStatus(ctx, ka(2), "processing", "back", claude)
	wantCode(t, err, core.Invalid)
	_, err = s.FailVerify(ctx, ka(2), "gap", claude)
	wantCode(t, err, core.Invalid)
	evidence := "- AC 1: yes, `go test` passes"
	c, err := s.PassCard(ctx, ka(2), evidence, claude)
	if err != nil {
		t.Fatal(err)
	}
	e := last(c)
	if c.Status != "merged" || c.Pick != nil || c.PassedAt == nil || e.Kind != "pass" || e.Text != evidence || e.From != "verifying" || e.To != "merged" {
		t.Fatalf("passed story = %+v, last %+v", c, e)
	}
	due, _, err := s.MergeDue(ctx, repoA)
	if err != nil || slices.Contains(keys(due), ka(2)) {
		t.Fatalf("merge due = %v, %v: a goal never waits for the merge check", keys(due), err)
	}
}

func TestGoalBlockAndReopen(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(2))
	doneStory2(t, s)
	before, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	claude := hold(t, s, ka(2), agentA)
	gaps := "## 未達成的 AC\n\n- AC 1: no test\n\n```json\n[{\"type\":\"task\",\"subject\":\"Add the test\",\"summary\":\"why\",\"ac\":[\"a test covers it\"]}]\n```"
	c, err := s.BlockCard(ctx, ka(2), gaps, "", claude)
	if err != nil || c.Status != "blocked" || c.Pick != nil || last(c).Text != gaps || last(c).Kind != "block" {
		t.Fatalf("blocked story = %+v, %v", c, err)
	}
	after, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if len(after) != len(before) {
		t.Fatalf("blocking filed cards: %d -> %d", len(before), len(after))
	}
	if st := statusOf(t, s, ka(1)); st != "queued" {
		t.Fatalf("epic over a blocked story = %s", st)
	}

	task := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "fill the gap", Parent: new(ka(2))})
	got, _ := s.GetCard(ctx, ka(2))
	if got.Status != "queued" || last(got).Kind != "edit" {
		t.Fatalf("story after a new task = %s, last %+v", got.Status, last(got))
	}
	setStatus(t, s, task.Key, "merged")
	if st := statusOf(t, s, ka(2)); st != "verifying" {
		t.Fatalf("story after its new task merged = %s, want verifying", st)
	}
}

func TestGoalReopenedWhileVerifying(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(2))
	doneStory2(t, s)
	hold(t, s, ka(2), agentA)
	if _, err := s.CreateTree(ctx, repoA, new(ka(2)), core.NewTree{Type: "task", Subject: "more"}, human); err != nil {
		t.Fatal(err)
	}
	c, _ := s.GetCard(ctx, ka(2))
	if c.Status != "queued" || c.Pick != nil {
		t.Fatalf("verifying story after a new task = %s, pick %+v", c.Status, c.Pick)
	}
}

func TestGoalReopenedByMove(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	doneStory2(t, s)
	setStatus(t, s, ka(2), "merged")
	setStatus(t, s, ka(7), "merged")
	setStatus(t, s, ka(6), "merged")
	if _, err := s.UpdateCard(ctx, ka(8), core.CardPatch{SetParent: true, Parent: new(ka(6))}, human); err != nil {
		t.Fatal(err)
	}
	if st := statusOf(t, s, ka(6)); st != "queued" {
		t.Fatalf("merged story after a card moved in = %s", st)
	}
	if st := statusOf(t, s, ka(2)); st != "merged" {
		t.Fatalf("untouched story = %s", st)
	}
}

func TestGoalUnblock(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	doneStory2(t, s)
	setStatus(t, s, ka(2), "blocked")
	_, err := s.Unblock(ctx, ka(2), "queued", "go", human)
	wantCode(t, err, core.Invalid)
	c, err := s.Unblock(ctx, ka(2), "verifying", "verify again", human)
	if err != nil || c.Status != "verifying" || last(c).From != "blocked" || last(c).To != "verifying" {
		t.Fatalf("unblock to verifying = %+v, %v", c, err)
	}
	setStatus(t, s, ka(2), "blocked")
	c, err = s.Unblock(ctx, ka(2), "merged", "good enough", human)
	if err != nil || c.Status != "merged" || last(c).To != "merged" {
		t.Fatalf("unblock to merged = %+v, %v", c, err)
	}
	_, err = s.Unblock(ctx, ka(3), "merged", "no", human)
	wantCode(t, err, core.Forbidden)
}

// goalsProvider is a goose provider over the embedded migrations with the Go ones registered.
func goalsProvider(t *testing.T) (*sql.DB, *goose.Provider) {
	t.Helper()
	var db *sql.DB
	var p *goose.Provider
	var err error
	if backend == "postgres" {
		if db, err = sql.Open("pgx", testDB(t).DSN); err != nil {
			t.Fatal(err)
		}
		fsys, _ := fs.Sub(migrations.FS, "postgres")
		p, err = goose.NewProvider(goose.DialectPostgres, db, fsys, goose.WithGoMigrations(goalsMigration(postgresDialect{})))
	} else {
		if db, err = openSQLiteDB(filepath.Join(t.TempDir(), "cardout.db")); err != nil {
			t.Fatal(err)
		}
		fsys, _ := fs.Sub(migrations.FS, "sqlite")
		p, err = goose.NewProvider(goose.DialectSQLite3, db, fsys, goose.WithGoMigrations(sqliteMigrations()...))
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, p
}

func TestMigrationKeepsMergedGoals(t *testing.T) {
	ctx := context.Background()
	db, p := goalsProvider(t)
	if _, err := p.UpTo(ctx, goalsVersion-1); err != nil {
		t.Fatal(err)
	}
	insert := func(id int, typ, status string, parent int) {
		t.Helper()
		var par any
		if parent > 0 {
			par = ka(parent)
		}
		q := "INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at, parent) VALUES ($1, $2, $3, $4, $5, 's', $3, 'a', 'b', $6)"
		if backend != "postgres" {
			q = "INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at, parent) VALUES (?1, ?2, ?3, ?4, ?5, 's', ?3, 'a', 'b', ?6)"
		}
		if _, err := db.Exec(q, ka(id), repoA, id, typ, status, par); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("INSERT INTO repos (hash, name, next_id) VALUES ('" + repoA + "', 'a', 20)"); err != nil {
		t.Fatal(err)
	}
	// Epic 1: story 2 (task 3 merged, task 4 closed) and story 5 of closed task 6: merged.
	insert(1, "epic", "initial", 0)
	insert(2, "story", "initial", 1)
	insert(3, "task", "merged", 2)
	insert(4, "task", "closed", 2)
	insert(5, "story", "initial", 1)
	insert(6, "task", "closed", 5)
	// Story 7 still has an open task: stays derived. Story 9 is closed.
	insert(7, "story", "initial", 0)
	insert(8, "task", "processing", 7)
	insert(9, "story", "closed", 0)
	insert(10, "task", "merged", 9)
	if _, err := p.UpTo(ctx, goalsVersion); err != nil {
		t.Fatal(err)
	}
	const cols = "SELECT key, status FROM cards WHERE type IN ('epic', 'story') ORDER BY id"
	want := []string{"[" + ka(1) + " merged]", "[" + ka(2) + " merged]", "[" + ka(5) + " initial]", "[" + ka(7) + " initial]", "[" + ka(9) + " closed]"}
	if got := dumpRows(t, db, cols); !slices.Equal(got, want) {
		t.Fatalf("goals after up = %v, want %v", got, want)
	}
	if _, err := p.DownTo(ctx, goalsVersion-1); err != nil {
		t.Fatal(err)
	}
	if got := dumpRows(t, db, "SELECT DISTINCT status FROM cards WHERE type IN ('epic', 'story') AND status <> 'closed'"); !slices.Equal(got, []string{"[initial]"}) {
		t.Fatalf("goals after down = %v", got)
	}
}

func TestImportLegacyBoardKeepsMergedGoals(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	doneStory2(t, s)
	b, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{core.LegacyBoardVersion, core.BoardVersion} {
		b.Version = version
		dst := open(t)
		if _, err := dst.ImportBoard(ctx, b, core.OnConflictRefuse); err != nil {
			t.Fatalf("import v%d: %v", version, err)
		}
		want := map[int]string{core.LegacyBoardVersion: "merged", core.BoardVersion: "verifying"}[version]
		if st := statusOf(t, dst, ka(2)); st != want {
			t.Fatalf("story imported from v%d = %s, want %s", version, st, want)
		}
	}
}
