package sqlstore

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/migrations"
)

func depend(t *testing.T, s *SQL, key string, by core.Actor, deps ...string) core.Card {
	t.Helper()
	c, err := s.DependCard(context.Background(), key, deps, by)
	if err != nil {
		t.Fatalf("DependCard %s on %v: %v", key, deps, err)
	}
	return c
}

func TestDependCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	c := depend(t, s, ka(3), human, " "+strings.ToLower(ka(4)), ka(5), ka(4), "")
	if !slices.Equal(c.DependsOn, []string{ka(4), ka(5)}) || last(c).Kind != "link" || last(c).Text != "Depends on "+ka(4)+", "+ka(5) {
		t.Fatalf("depends = %v, last %+v", c.DependsOn, last(c))
	}
	if !slices.Equal(c.WaitingOn, []string{ka(4), ka(5)}) {
		t.Fatalf("waitingOn = %v", c.WaitingOn)
	}
	n := len(c.Activity)
	if c = depend(t, s, ka(3), human, ka(4), ka(5)); len(c.Activity) != n {
		t.Fatal("the same dependencies logged an event")
	}
	if c = depend(t, s, ka(3), human); len(c.DependsOn) != 0 || c.DependsOn == nil || last(c).Text != "Dependencies cleared" {
		t.Fatalf("clear = %v, %+v", c.DependsOn, last(c))
	}
	if c, _ = s.GetCard(ctx, ka(8)); c.DependsOn == nil || c.WaitingOn == nil {
		t.Fatalf("a card without dependencies = %v, %v; want empty lists", c.DependsOn, c.WaitingOn)
	}

	giveAC(t, s, ka(5))
	queue(t, s, ka(5))
	_, err := s.DependCard(ctx, ka(5), []string{ka(4)}, agentA)
	wantCode(t, err, core.Forbidden) // not held
	if c = depend(t, s, ka(5), hold(t, s, ka(5), agentA), ka(4)); last(c).Actor != agentA || c.Pick == nil {
		t.Fatalf("agent depend = %+v", c)
	}
}

func TestDependCardRejects(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	depend(t, s, ka(4), human, ka(3))
	depend(t, s, ka(5), human, ka(4))
	setStatus(t, s, ka(8), "closed")
	setStatus(t, s, ka(7), "merged")
	for _, tc := range []struct {
		key  string
		deps []string
		code core.Code
	}{
		{ka(3), []string{ka(99)}, core.NotFound},
		{ka(3), []string{kb(1)}, core.CrossRepo},
		{ka(3), []string{ka(3)}, core.Invalid},
		{ka(3), []string{ka(2)}, core.Invalid},        // a story
		{ka(3), []string{ka(8)}, core.Invalid},        // closed
		{ka(3), []string{ka(4)}, core.Invalid},        // 4 waits on 3
		{ka(3), []string{ka(7), ka(5)}, core.Invalid}, // 5 waits on 4 waits on 3
		{ka(2), []string{ka(3)}, core.Invalid},        // a story cannot wait
		{ka(7), []string{ka(3)}, core.Forbidden},      // merged
		{ka(8), []string{ka(3)}, core.Forbidden},      // closed
	} {
		_, err := s.DependCard(ctx, tc.key, tc.deps, human)
		if core.CodeOf(err) != tc.code {
			t.Fatalf("%s on %v: %v, want %s", tc.key, tc.deps, err, tc.code)
		}
	}
	many := make([]string, core.MaxDepends+1)
	for i := range many {
		many[i] = ka(100 + i)
	}
	_, err := s.DependCard(ctx, ka(3), many, human)
	wantCode(t, err, core.Invalid)
	if c, _ := s.GetCard(ctx, ka(3)); len(c.DependsOn) != 0 {
		t.Fatalf("a rejected dependency was stored: %v", c.DependsOn)
	}
	// A diamond is not a cycle.
	setStatus(t, s, ka(7), "initial")
	depend(t, s, ka(7), human, ka(4), ka(5))
}

func TestDependsOnRefs(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	count := func() int {
		list, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
		return len(list)
	}
	task := func(subject, ref string, deps ...string) core.NewTree {
		return core.NewTree{Type: "task", Subject: subject, Ref: ref, DependsOn: deps}
	}

	// refs resolve to the cards filed earlier in the call, across roots, matched case-sensitively
	nodes, err := s.FileTrees(ctx, repoA, new(ka(1)), []core.NewTree{
		{Type: "story", Subject: "s", Ref: "story", Children: []core.NewTree{
			task("T1", "t1"), task("T1 upper", "T1"), task("T2", "", " t1", "T1", ka(3)),
		}},
		{Type: "story", Subject: "s2", Children: []core.NewTree{task("T3", "", "t1")}},
	}, false, human)
	if err != nil {
		t.Fatal(err)
	}
	t1, upper, t2 := nodes[0].Children[0].Card, nodes[0].Children[1].Card, nodes[0].Children[2].Card
	if !slices.Equal(t2.DependsOn, []string{t1.Key, upper.Key, ka(3)}) || t1.Key == upper.Key {
		t.Fatalf("T2 depends on %v, want %s, %s, %s", t2.DependsOn, t1.Key, upper.Key, ka(3))
	}
	if t3 := nodes[1].Children[0].Card; !slices.Equal(t3.DependsOn, []string{t1.Key}) {
		t.Fatalf("T3 depends on %v, want %s", t3.DependsOn, t1.Key)
	}

	// a bad, repeated or forward ref files nothing; an unknown name is still not found
	n := count()
	for _, tc := range []struct {
		roots []core.NewTree
		code  core.Code
		text  string
	}{
		{[]core.NewTree{{Type: "story", Subject: "s", Children: []core.NewTree{task("a", "t1"), task("b", "t1")}}}, core.Invalid, "used twice"},
		{[]core.NewTree{{Type: "story", Subject: "s", Ref: "x"}, {Type: "story", Subject: "s", Children: []core.NewTree{task("a", "x")}}}, core.Invalid, "used twice"},
		{[]core.NewTree{{Type: "story", Subject: "s", Children: []core.NewTree{task("a", "1t")}}}, core.Invalid, `ref "1t"`},
		{[]core.NewTree{{Type: "story", Subject: "s", Children: []core.NewTree{task("a", strings.Repeat("a", 33))}}}, core.Invalid, "ref"},
		{[]core.NewTree{{Type: "story", Subject: "s", Children: []core.NewTree{task("a", "co-7")}}}, core.Invalid, "CO-"},
		{[]core.NewTree{{Type: "story", Subject: "s", Children: []core.NewTree{task("a", "", "t2"), task("b", "t2")}}}, core.Invalid, "filed later"},
		{[]core.NewTree{{Type: "story", Subject: "s", Children: []core.NewTree{task("a", "t1", "t1")}}}, core.Invalid, "filed later"},
		{[]core.NewTree{{Type: "story", Subject: "s", Children: []core.NewTree{task("a", "t1"), task("b", "", "<T1>")}}}, core.NotFound, "<T1>"},
	} {
		_, err := s.FileTrees(ctx, repoA, new(ka(1)), tc.roots, false, human)
		if core.CodeOf(err) != tc.code || !strings.Contains(err.Error(), tc.text) {
			t.Errorf("%+v: %v, want %s with %q", tc.roots, err, tc.code, tc.text)
		}
	}
	if after := count(); after != n {
		t.Fatalf("rejected trees left %d cards, want %d", after, n)
	}
}

func TestDependsOnFiling(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "after", DependsOn: []string{ka(3), ka(4)}})
	if !slices.Equal(c.DependsOn, []string{ka(3), ka(4)}) || last(c).Text != "Depends on "+ka(3)+", "+ka(4) {
		t.Fatalf("filed = %v, %+v", c.DependsOn, last(c))
	}
	for _, in := range []core.NewCard{
		{Repo: repoA, Type: "story", Subject: "x", DependsOn: []string{ka(3)}},
		{Repo: repoA, Type: "task", Subject: "x", DependsOn: []string{kb(1)}},
		{Repo: repoA, Type: "task", Subject: "x", DependsOn: []string{ka(99)}},
	} {
		if _, err := s.CreateCard(ctx, in, human); err == nil {
			t.Fatalf("CreateCard %+v was accepted", in)
		}
	}

	node, err := s.CreateTree(ctx, repoA, nil, core.NewTree{Type: "story", Subject: "s", Children: []core.NewTree{
		{Type: "task", Subject: "t", DependsOn: []string{ka(5)}},
	}}, human)
	if err != nil || !slices.Equal(node.Children[0].Card.DependsOn, []string{ka(5)}) {
		t.Fatalf("tree = %+v, %v", node, err)
	}
	if _, err := s.CreateTree(ctx, repoA, nil, core.NewTree{Type: "task", Subject: "t", DependsOn: []string{ka(2)}}, human); core.CodeOf(err) != core.Invalid {
		t.Fatalf("tree on a story = %v", err)
	}

	deps := []string{ka(8)}
	if c, err = s.UpdateCard(ctx, ka(3), core.CardPatch{DependsOn: &deps}, human); err != nil || !slices.Equal(c.DependsOn, deps) || last(c).Kind != "edit" {
		t.Fatalf("patch = %v, %v", c.DependsOn, err)
	}
	cycle := []string{ka(3)}
	_, err = s.UpdateCard(ctx, ka(8), core.CardPatch{DependsOn: &cycle}, human)
	wantCode(t, err, core.Invalid)
	story := "story"
	_, err = s.UpdateCard(ctx, ka(3), core.CardPatch{Type: &story}, human)
	wantCode(t, err, core.Invalid) // it has dependencies
	_, err = s.UpdateCard(ctx, ka(8), core.CardPatch{Type: &story}, human)
	wantCode(t, err, core.Invalid) // 3 depends on it
	if _, err = s.UpdateCard(ctx, ka(4), core.CardPatch{Type: new("bug")}, human); err != nil {
		t.Fatalf("task to bug: %v", err)
	}
}

// TestDependsOnDispatch: A ranks before B but depends on it, both queued.
func TestDependsOnDispatch(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	a, b := ka(3), ka(4)
	depend(t, s, a, human, b)
	for _, k := range []string{a, b} {
		giveAC(t, s, k)
		queue(t, s, k)
	}
	c, _ := s.GetCard(ctx, a)
	if !slices.Equal(c.WaitingOn, []string{b}) {
		t.Fatalf("waitingOn = %v", c.WaitingOn)
	}
	_, err := s.PickCard(ctx, a, nil, agentA)
	wantCode(t, err, core.Forbidden)
	if !strings.Contains(err.Error(), "waits on "+b) {
		t.Fatalf("pick error = %v", err)
	}
	if c, _ = s.GetCard(ctx, a); c.Pick != nil || c.Status != "queued" {
		t.Fatalf("a refused pick changed the card: %+v", c)
	}

	claude := hold(t, s, b, agentA)
	if _, err := s.SetStatus(ctx, b, "planning", "go", claude); err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, b, "verifying")
	if c, _ = s.GetCard(ctx, a); len(c.WaitingOn) != 1 {
		t.Fatalf("waitingOn before the pass = %v", c.WaitingOn)
	}
	if _, err := s.PassCard(ctx, b, "ok", claude); err != nil {
		t.Fatal(err)
	}
	if c, _ = s.GetCard(ctx, a); len(c.WaitingOn) != 0 {
		t.Fatalf("waitingOn after the pass = %v", c.WaitingOn)
	}
	mustPick(t, s, a, agentB)
	if c, _ = s.GetCard(ctx, a); len(c.WaitingOn) != 0 || !slices.Equal(c.DependsOn, []string{b}) {
		t.Fatalf("picked = %v, %v", c.DependsOn, c.WaitingOn)
	}

	// Merged satisfies; anything short of a pass does not, and the card stays queued.
	for _, status := range []string{"merged", "processing", "blocked", "closed"} {
		dep := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "dep"})
		w := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "w", AC: []string{"ok"}, DependsOn: []string{dep.Key}})
		setStatus(t, s, dep.Key, status)
		setStatus(t, s, w.Key, "queued")
		c, _ := s.GetCard(ctx, w.Key)
		waits := status != "merged"
		if got := len(c.WaitingOn) > 0; got != waits {
			t.Fatalf("dependency %s: waitingOn = %v", status, c.WaitingOn)
		}
		if closed := status == "closed"; closed != slices.Equal(c.ClosedDeps, []string{dep.Key}) || !closed && len(c.ClosedDeps) != 0 {
			t.Fatalf("dependency %s: closedDeps = %v", status, c.ClosedDeps)
		}
		_, err := s.PickCard(ctx, w.Key, nil, agentA)
		if waits {
			wantCode(t, err, core.Forbidden)
		} else if err != nil {
			t.Fatalf("dependency %s: pick = %v", status, err)
		}
	}
}

// TestDependsOnClosedAfterMerge: a dependency closed after it passed or merged is done, so the card
// waiting on it is free; one closed having neither passed nor merged still holds it back.
func TestDependsOnClosedAfterMerge(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		close func(t *testing.T, s *SQL, dep string)
		waits bool
	}{
		{"merged then CloseMerged", func(t *testing.T, s *SQL, dep string) {
			merge(t, s, dep)
			if _, err := s.CloseMerged(ctx, repoA, "tidy", human); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"merged then CloseCard", func(t *testing.T, s *SQL, dep string) {
			merge(t, s, dep)
			if _, err := s.CloseCard(ctx, dep, "done", human); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"passed then closed", func(t *testing.T, s *SQL, dep string) {
			passed(t, s, dep)
			if _, err := s.CloseCard(ctx, dep, "dropped", human); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"closed unworked", func(t *testing.T, s *SQL, dep string) {
			if _, err := s.CloseCard(ctx, dep, "dropped", human); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			dep, w := ka(3), ka(4)
			depend(t, s, w, human, dep)
			giveAC(t, s, w)
			queue(t, s, w)
			tc.close(t, s, dep)
			if c, _ := s.GetCard(ctx, dep); c.Status != "closed" {
				t.Fatalf("dependency status = %s", c.Status)
			}

			want := []string{}
			if tc.waits {
				want = []string{dep}
			}
			got, _ := s.GetCard(ctx, w)
			listed, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(listed, func(c core.Card) bool { return c.Key == w })
			for _, c := range []core.Card{got, listed[i]} {
				if !slices.Equal(c.WaitingOn, want) || !slices.Equal(c.ClosedDeps, want) {
					t.Fatalf("waitingOn = %v, closedDeps = %v, want %v", c.WaitingOn, c.ClosedDeps, want)
				}
			}
			_, err = s.PickCard(ctx, w, nil, agentB)
			if tc.waits {
				wantCode(t, err, core.Forbidden)
			} else if err != nil {
				t.Fatalf("pick = %v", err)
			}
		})
	}
}

// merge passes key and lands it through the merge check.
func merge(t *testing.T, s *SQL, key string) {
	t.Helper()
	passed(t, s, key)
	res, err := s.MergeCheck(context.Background(), repoA, core.MergeScan{Landed: []core.Landing{{Key: key}}, Checked: []string{key}}, core.System)
	if err != nil || !slices.Equal(res.Merged, []string{key}) {
		t.Fatalf("merge %s: %+v, %v", key, res, err)
	}
}

func TestMigrationDependsOn(t *testing.T) {
	ctx := context.Background()
	var db *sql.DB
	var p *goose.Provider
	var err error
	if backend == "postgres" {
		if db, err = sql.Open("pgx", testDB(t).DSN); err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		fsys, _ := fs.Sub(migrations.FS, "postgres")
		p, err = goose.NewProvider(goose.DialectPostgres, db, fsys)
	} else {
		if db, err = openSQLiteDB(filepath.Join(t.TempDir(), "cardout.db")); err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		fsys, _ := fs.Sub(migrations.FS, "sqlite")
		p, err = goose.NewProvider(goose.DialectSQLite3, db, fsys, goose.WithGoMigrations(sqliteMigrations()...))
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 11); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoA + "', 'a', 3)",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at, stacked_on) VALUES ('" + ka(1) + "', '" + repoA + "', 1, 'task', 'queued', 'kept', 0, 'a', 'b', NULL)",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at, stacked_on) VALUES ('" + ka(2) + "', '" + repoA + "', 2, 'task', 'verifying', 'base', 1, 'a', 'b', '" + ka(1) + "')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const cols = "SELECT key, status, subject, stacked_on FROM cards ORDER BY key"
	before := dumpRows(t, db, cols)
	if _, err := p.UpTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	if got := dumpRows(t, db, "SELECT DISTINCT depends_on FROM cards"); !slices.Equal(got, []string{"[<nil>]"}) {
		t.Fatalf("depends_on after up = %v", got)
	}
	if got := dumpRows(t, db, cols); !slices.Equal(got, before) {
		t.Fatalf("rows after up = %v, want %v", got, before)
	}
	if _, err := db.Exec("UPDATE cards SET depends_on = '[\"" + ka(2) + "\"]' WHERE key = '" + ka(1) + "'"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 11); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := db.Exec("SELECT depends_on FROM cards"); err == nil {
		t.Fatal("depends_on survived the down migration")
	}
	if got := dumpRows(t, db, cols); !slices.Equal(got, before) {
		t.Fatalf("rows after down = %v, want %v", got, before)
	}
	if _, err := p.UpTo(ctx, 12); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
