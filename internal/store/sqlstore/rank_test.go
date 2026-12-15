package sqlstore

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// listed returns repo's cards as ListCards gives them, in rank order.
func listed(t *testing.T, s *SQL, repo string) []core.Card {
	t.Helper()
	cards, err := s.ListCards(context.Background(), core.CardFilter{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	return cards
}

// preorder lists n's cards as a tree is filed: the root, then each child's own tree.
func preorder(n core.Node) []core.Card {
	out := []core.Card{n.Card}
	for _, c := range n.Children {
		out = append(out, preorder(c)...)
	}
	return out
}

// mustMove moves key to to and returns the result.
func mustMove(t *testing.T, s *SQL, key string, to core.Target) core.Moved {
	t.Helper()
	m, err := s.MoveCard(context.Background(), key, to, human)
	if err != nil {
		t.Fatalf("MoveCard %s %+v: %v", key, to, err)
	}
	return m
}

// setRanks stores rank(id) as the rank of each card of repo A, as an old or imported board has them.
func setRanks(t *testing.T, s *SQL, rank func(id int) int64) {
	t.Helper()
	for _, c := range listed(t, s, repoA) {
		if _, err := s.db.Exec(s.q("UPDATE cards SET rank = ? WHERE key = ?"), rank(c.ID), c.Key); err != nil {
			t.Fatal(err)
		}
	}
}

// wantOnlyChanged fails unless the ranks stored now differ from before for exactly the keys given.
func wantOnlyChanged(t *testing.T, s *SQL, before map[string]int64, keys ...string) map[string]int64 {
	t.Helper()
	after := ranks(t, s)
	for k, r := range after {
		was, existed := before[k]
		if changed := !existed || was != r; changed != slices.Contains(keys, k) {
			t.Fatalf("%s rank %d -> %d (existed %v), want only %v written", k, was, r, existed, keys)
		}
	}
	return after
}

// denseModel is the old scheme: the repository's keys in order, every write renumbering them all.
type denseModel []string

func (m *denseModel) insert(top bool, keys ...string) {
	if top {
		*m = append(slices.Clone(keys), *m...)
		return
	}
	*m = append(*m, keys...)
}

func (m *denseModel) move(key, anchor string, after bool) {
	order := slices.DeleteFunc(*m, func(k string) bool { return k == key })
	at := slices.Index(order, anchor)
	if after {
		at++
	}
	*m = slices.Insert(order, at, key)
}

// TestRankOrderMatchesDenseModel: whatever is filed and moved, the cards read back in the order
// the old dense scheme gives, each with a rank of its own.
func TestRankOrderMatchesDenseModel(t *testing.T) {
	for _, seed := range []uint64{1, 2, 3} {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			ctx := context.Background()
			rng := rand.New(rand.NewPCG(seed, 7))
			s := open(t)
			addRepo(t, s, repoA, "cmj/cardout")
			var model denseModel
			issue, respaced, steps := 0, 0, 220
			if testing.Short() {
				steps = 60
			}
			pick := func() string { return model[rng.IntN(len(model))] }
			other := func(not string) string {
				for {
					if k := pick(); k != not {
						return k
					}
				}
			}
			move := func(key, anchor string, after bool) {
				to := core.Target{Before: anchor}
				if after {
					to = core.Target{After: anchor}
				}
				m := mustMove(t, s, key, to)
				model.move(key, anchor, after)
				if m.Respaced {
					respaced++
				}
				if !slices.Equal(keys(m.Cards), model) {
					t.Fatalf("move %s %+v returned %v, want %v", key, to, keys(m.Cards), []string(model))
				}
			}
			for step := range steps {
				op := rng.IntN(10)
				if len(model) < 3 {
					op = rng.IntN(3)
				}
				if len(model) > 60 && op < 3 {
					op = 3 + rng.IntN(7)
				}
				switch op {
				case 0: // one card, at the top or the bottom
					top := rng.IntN(2) == 0
					place := "bottom"
					if top {
						place = "top"
					}
					c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "t", Place: place})
					model.insert(top, c.Key)
				case 1: // several trees at once: each root, then the cards beneath it
					var roots []core.NewTree
					for range 1 + rng.IntN(3) {
						root := core.NewTree{Type: "task", Subject: "t"}
						if rng.IntN(2) == 0 {
							root = core.NewTree{Type: "story", Subject: "s"}
							for range 1 + rng.IntN(2) {
								root.Children = append(root.Children, core.NewTree{Type: "task", Subject: "c"})
							}
						}
						roots = append(roots, root)
					}
					nodes, err := s.FileTrees(ctx, repoA, nil, roots, false, human)
					if err != nil {
						t.Fatal(err)
					}
					for _, n := range nodes {
						model.insert(false, keys(preorder(n))...)
					}
				case 2: // issues, at the bottom in the order given
					var in []core.NewIssue
					for range 1 + rng.IntN(3) {
						issue++
						in = append(in, newIssue(issue, "task", "issue"))
					}
					out, err := s.ImportIssues(ctx, repoA, in, human)
					if err != nil {
						t.Fatal(err)
					}
					model.insert(false, keys(out.Imported)...)
				case 3, 4, 5: // before or after any other card
					key := pick()
					move(key, other(key), rng.IntN(2) == 0)
				case 6: // to an end
					if key := pick(); rng.IntN(2) == 0 && key != model[0] {
						move(key, model[0], false)
					} else if key != model[len(model)-1] {
						move(key, model[len(model)-1], true)
					}
				case 7: // onto a neighbour: where it already is, or one step over it
					i := rng.IntN(len(model) - 1)
					key, next := model[i], model[i+1]
					move(key, next, rng.IntN(2) == 0)
				default: // again and again into one gap, until it is exhausted
					anchor := pick()
					for range 1 + rng.IntN(20) {
						move(other(anchor), anchor, false)
					}
				}
				got := listed(t, s, repoA)
				if !slices.Equal(keys(got), model) {
					t.Fatalf("step %d (op %d): order %v, want %v", step, op, keys(got), []string(model))
				}
				wantRanks(t, got)
			}
			if !testing.Short() && respaced == 0 {
				t.Fatal("no move exhausted a gap: the sequence never respaced")
			}
		})
	}
}

// TestRankInsertWritesNoOtherRow: a card goes rankGap past an end of its repository, cards filed
// together rankGap apart in filing order, and no other card's rank is written.
func TestRankInsertWritesNoOtherRow(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	addRepo(t, s, repoA, "cmj/cardout")
	if c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "first", Place: "top"}); c.Rank != 0 {
		t.Fatalf("first card of a repository: rank %d, want 0", c.Rank)
	}
	before := ranks(t, s)

	top := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "top", Place: "top"})
	if top.Rank != -rankGap {
		t.Fatalf("top rank = %d, want %d", top.Rank, -rankGap)
	}
	before = wantOnlyChanged(t, s, before, top.Key)
	bottom := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "bottom"})
	if bottom.Rank != rankGap {
		t.Fatalf("bottom rank = %d, want %d", bottom.Rank, rankGap)
	}
	before = wantOnlyChanged(t, s, before, bottom.Key)
	top2 := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "top again", Place: "top"})
	if top2.Rank != -2*rankGap {
		t.Fatalf("second top rank = %d, want %d", top2.Rank, -2*rankGap)
	}
	before = wantOnlyChanged(t, s, before, top2.Key)

	nodes, err := s.FileTrees(ctx, repoA, nil, []core.NewTree{
		{Type: "story", Subject: "s", Children: []core.NewTree{{Type: "task", Subject: "a"}, {Type: "task", Subject: "b"}}},
		{Type: "task", Subject: "c"},
	}, false, human)
	if err != nil {
		t.Fatal(err)
	}
	filed := append(preorder(nodes[0]), preorder(nodes[1])...)
	for i, c := range filed {
		if want := int64(i+2) * rankGap; c.Rank != want {
			t.Fatalf("filed card %d (%s): rank %d, want %d", i, c.Key, c.Rank, want)
		}
	}
	before = wantOnlyChanged(t, s, before, keys(filed)...)

	out, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(1, "task", "one"), newIssue(2, "bug", "two")}, human)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range out.Imported {
		if want := int64(i+6) * rankGap; c.Rank != want {
			t.Fatalf("imported issue %d: rank %d, want %d", i, c.Rank, want)
		}
	}
	wantOnlyChanged(t, s, before, keys(out.Imported)...)

	filedIntoEmpty := open(t)
	addRepo(t, filedIntoEmpty, repoA, "cmj/cardout")
	nodes, err = filedIntoEmpty.FileTrees(ctx, repoA, nil, []core.NewTree{{Type: "task", Subject: "a"}, {Type: "task", Subject: "b"}}, false, human)
	if err != nil || nodes[0].Card.Rank != 0 || nodes[1].Card.Rank != rankGap {
		t.Fatalf("trees filed into an empty repository: %+v, %v; want ranks 0 and %d", nodes, err, rankGap)
	}
}

// TestRankMoveWritesOneRow: a move with room between its new neighbours writes the moved card's
// rank alone — the midpoint, or rankGap past an end — and one to where the card is writes none.
func TestRankMoveWritesOneRow(t *testing.T) {
	s := fixture(t)
	before := ranks(t, s)
	for id := 1; id <= 8; id++ {
		if want := int64(id-1) * rankGap; before[ka(id)] != want {
			t.Fatalf("fixture rank of %s = %d, want %d", ka(id), before[ka(id)], want)
		}
	}
	for _, tc := range []struct {
		name string
		key  string
		to   core.Target
		rank int64
	}{
		{"before, mid-list", ka(7), core.Target{Before: ka(3)}, rankGap + rankGap/2},
		{"after, mid-list", ka(8), core.Target{After: ka(4)}, 3*rankGap + rankGap/2},
		{"to the top", ka(5), core.Target{Before: ka(1)}, -rankGap},
		{"to the bottom", ka(2), core.Target{After: ka(6)}, 6 * rankGap},
		{"past the moved card's old place", ka(3), core.Target{After: ka(2)}, 7 * rankGap},
	} {
		m := mustMove(t, s, tc.key, tc.to)
		if m.Respaced {
			t.Fatalf("%s: respaced", tc.name)
		}
		before = wantOnlyChanged(t, s, before, tc.key)
		if before[tc.key] != tc.rank {
			t.Fatalf("%s: rank %d, want %d", tc.name, before[tc.key], tc.rank)
		}
		wantRanks(t, m.Cards)
	}

	order := keys(listed(t, s, repoA))
	for i, key := range order {
		var to core.Target
		if i+1 < len(order) {
			to = core.Target{Before: order[i+1]}
		} else {
			to = core.Target{After: order[i-1]}
		}
		if m := mustMove(t, s, key, to); m.Respaced || !slices.Equal(keys(m.Cards), order) {
			t.Fatalf("move of %s to where it is: respaced %v, order %v", key, m.Respaced, keys(m.Cards))
		}
		wantOnlyChanged(t, s, before)
	}
	if got := full(t, s, core.Card{Key: order[0]}); last(got).Kind != "reorder" {
		t.Fatalf("a move to where the card is logged %+v, want a reorder event", last(got))
	}
}

// TestRankRespacesOnlyOnExhaustedGap: each move into one gap halves it, so a gap of rankGap takes
// 16 moves; the 17th finds no rank left, respaces the repository rankGap apart and says so.
func TestRankRespacesOnlyOnExhaustedGap(t *testing.T) {
	s := fixture(t)
	want := []string{ka(1), ka(2), ka(3), ka(4), ka(5), ka(6), ka(7), ka(8)}
	model := denseModel(want)
	for i := range 16 {
		key := ka(7 + i%2)
		before := ranks(t, s)
		if m := mustMove(t, s, key, core.Target{Before: ka(3)}); m.Respaced {
			t.Fatalf("move %d respaced with the gap not yet exhausted", i+1)
		}
		wantOnlyChanged(t, s, before, key)
		model.move(key, ka(3), false)
	}
	m := mustMove(t, s, ka(7), core.Target{Before: ka(3)})
	model.move(ka(7), ka(3), false)
	if !m.Respaced {
		t.Fatal("the move into an exhausted gap did not respace")
	}
	if !slices.Equal(keys(m.Cards), model) {
		t.Fatalf("order after the respace = %v, want %v", keys(m.Cards), []string(model))
	}
	for i, c := range m.Cards {
		if c.Rank != int64(i)*rankGap {
			t.Fatalf("respaced rank of %s = %d, want %d", c.Key, c.Rank, int64(i)*rankGap)
		}
	}
	before := ranks(t, s)
	if m := mustMove(t, s, ka(8), core.Target{Before: ka(3)}); m.Respaced {
		t.Fatal("the move after a respace respaced again")
	}
	wantOnlyChanged(t, s, before, ka(8))
	if b := listed(t, s, repoB); len(b) != 1 || b[0].Rank != 0 {
		t.Fatalf("repo B after repo A respaced = %+v", b)
	}
}

// TestRankDenseBoard: a board ranked 0, 1, 2… by the old scheme or an import stays valid; its
// ends still take a card in one write, and its first mid-list move respaces it once.
func TestRankDenseBoard(t *testing.T) {
	s := fixture(t)
	setRanks(t, s, func(id int) int64 { return int64(id - 1) })
	before := ranks(t, s)

	if m := mustMove(t, s, ka(8), core.Target{Before: ka(1)}); m.Respaced {
		t.Fatal("a move to the top of a dense board respaced")
	}
	before = wantOnlyChanged(t, s, before, ka(8))
	if before[ka(8)] != -rankGap {
		t.Fatalf("top rank = %d, want %d", before[ka(8)], -rankGap)
	}
	c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "new"})
	if c.Rank != 6+rankGap {
		t.Fatalf("bottom rank on a dense board = %d, want %d", c.Rank, 6+rankGap)
	}
	before = wantOnlyChanged(t, s, before, c.Key)

	m := mustMove(t, s, ka(6), core.Target{After: ka(2)})
	want := []string{ka(8), ka(1), ka(2), ka(6), ka(3), ka(4), ka(5), ka(7), ka(9)}
	if !m.Respaced || !slices.Equal(keys(m.Cards), want) {
		t.Fatalf("first mid-list move: respaced %v, order %v, want %v", m.Respaced, keys(m.Cards), want)
	}
	for i, c := range m.Cards {
		if c.Rank != int64(i)*rankGap {
			t.Fatalf("respaced rank of %s = %d", c.Key, c.Rank)
		}
	}
	before = ranks(t, s)
	if m := mustMove(t, s, ka(7), core.Target{Before: ka(3)}); m.Respaced {
		t.Fatal("the second mid-list move respaced again")
	}
	wantOnlyChanged(t, s, before, ka(7))
}

// TestRankDemoBoard: the demo board loads with its dense ranks and takes moves like any other.
func TestRankDemoBoard(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s := openFixed(t, &now)
	if seeded, err := s.SeedDemo(context.Background()); err != nil || !seeded {
		t.Fatalf("SeedDemo = %v, %v", seeded, err)
	}
	model := denseModel(keys(listed(t, s, repoA)))
	if len(model) != 11 {
		t.Fatalf("demo cards = %v", []string(model))
	}
	first := mustMove(t, s, model[8], core.Target{Before: model[2]})
	model.move(model[8], model[2], false)
	if !first.Respaced || !slices.Equal(keys(first.Cards), model) {
		t.Fatalf("first demo move: respaced %v, order %v, want %v", first.Respaced, keys(first.Cards), []string(model))
	}
	second := mustMove(t, s, model[10], core.Target{After: model[4]})
	model.move(model[10], model[4], true)
	if second.Respaced || !slices.Equal(keys(second.Cards), model) {
		t.Fatalf("second demo move: respaced %v, order %v, want %v", second.Respaced, keys(second.Cards), []string(model))
	}
}

// TestRankTies: cards an import left on one rank read in id order, and a move among them keeps
// that order for the rest.
func TestRankTies(t *testing.T) {
	s := fixture(t)
	setRanks(t, s, func(id int) int64 { return int64(-3 + (id-1)/3) }) // -3 -3 -3 -2 -2 -2 -1 -1
	model := denseModel{ka(1), ka(2), ka(3), ka(4), ka(5), ka(6), ka(7), ka(8)}
	if got := keys(listed(t, s, repoA)); !slices.Equal(got, model) {
		t.Fatalf("tied ranks read as %v, want id order", got)
	}

	before := ranks(t, s)
	m := mustMove(t, s, ka(5), core.Target{Before: ka(1)}) // no card before the anchor: one row
	model.move(ka(5), ka(1), false)
	if m.Respaced || !slices.Equal(keys(m.Cards), model) || m.Cards[0].Rank != -3-rankGap {
		t.Fatalf("move before the first of a tie: respaced %v, order %v, rank %d", m.Respaced, keys(m.Cards), m.Cards[0].Rank)
	}
	before = wantOnlyChanged(t, s, before, ka(5))
	m = mustMove(t, s, ka(4), core.Target{After: ka(8)}) // no card after the anchor: one row
	model.move(ka(4), ka(8), true)
	if m.Respaced || !slices.Equal(keys(m.Cards), model) {
		t.Fatalf("move after the last of a tie: respaced %v, order %v", m.Respaced, keys(m.Cards))
	}
	wantOnlyChanged(t, s, before, ka(4))

	for _, tc := range []struct {
		key    string
		to     core.Target
		anchor string
		after  bool
	}{
		{ka(7), core.Target{Before: ka(2)}, ka(2), false}, // between two cards of one rank
		{ka(1), core.Target{After: ka(3)}, ka(3), true},
	} {
		setRanks(t, s, func(id int) int64 { return -3 })
		model = slices.Clone(keys(listed(t, s, repoA)))
		m := mustMove(t, s, tc.key, tc.to)
		model.move(tc.key, tc.anchor, tc.after)
		if !m.Respaced || !slices.Equal(keys(m.Cards), model) {
			t.Fatalf("move %s %+v among ties: respaced %v, order %v, want %v", tc.key, tc.to, m.Respaced, keys(m.Cards), []string(model))
		}
		wantRanks(t, m.Cards)
	}
}

// TestRankNegative: ranks below zero order and move like any others.
func TestRankNegative(t *testing.T) {
	s := fixture(t)
	setRanks(t, s, func(id int) int64 { return int64(id-20) * 10 })
	before := ranks(t, s)
	m := mustMove(t, s, ka(8), core.Target{Before: ka(2)})
	want := []string{ka(1), ka(8), ka(2), ka(3), ka(4), ka(5), ka(6), ka(7)}
	if m.Respaced || !slices.Equal(keys(m.Cards), want) {
		t.Fatalf("respaced %v, order %v, want %v", m.Respaced, keys(m.Cards), want)
	}
	if after := wantOnlyChanged(t, s, before, ka(8)); after[ka(8)] != -185 {
		t.Fatalf("rank between -190 and -180 = %d, want -185", after[ka(8)])
	}
	if c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "top", Place: "top"}); c.Rank != -190-rankGap {
		t.Fatalf("top rank = %d, want %d", c.Rank, -190-rankGap)
	}
}

// TestRankWrapOnDenseBoard: the card a wrap creates goes right after the converted card, also
// when no rank is left between that card and the next.
func TestRankWrapOnDenseBoard(t *testing.T) {
	s := fixture(t)
	setRanks(t, s, func(id int) int64 { return int64(id - 1) })
	convertOK(t, s, ka(6), core.Convert{Type: "epic", Mode: core.ModeWrap})
	got := listed(t, s, repoA)
	want := []string{ka(1), ka(2), ka(3), ka(4), ka(5), ka(6), ka(9), ka(7), ka(8)}
	if !slices.Equal(keys(got), want) {
		t.Fatalf("order = %v, want %v", keys(got), want)
	}
	wantRanks(t, got)
}

// TestRankBoardRoundTrip: an export carries each card's raw rank and an import stores it as it is.
func TestRankBoardRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	mustMove(t, s, ka(7), core.Target{Before: ka(3)})
	mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "top", Place: "top"})
	if _, err := s.db.Exec(s.q("UPDATE cards SET rank = ? WHERE key = ?"), int64(1)<<40, ka(8)); err != nil {
		t.Fatal(err)
	}
	want, order := ranks(t, s), keys(listed(t, s, repoA))
	if want[ka(9)] != -rankGap || want[ka(7)] != rankGap+rankGap/2 {
		t.Fatalf("ranks before the export = %v", want)
	}
	board, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst := openConfig(t, testDB(t))
	if _, err := dst.ImportBoard(ctx, board, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	if got := ranks(t, dst); !reflect.DeepEqual(got, want) {
		t.Fatalf("imported ranks = %v, want %v", got, want)
	}
	if got := keys(listed(t, dst, repoA)); !slices.Equal(got, order) {
		t.Fatalf("imported order = %v, want %v", got, order)
	}
}

// rankType is the declared type of cards.rank on PostgreSQL, and "" on SQLite, whose INTEGER
// holds 64 bits whatever it is called.
func rankType(t *testing.T, cfg Config) string {
	t.Helper()
	if backend != "postgres" {
		return ""
	}
	db, _, err := connect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var typ string
	if err := db.QueryRow("SELECT data_type FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'cards' AND column_name = 'rank'").Scan(&typ); err != nil {
		t.Fatal(err)
	}
	return typ
}

// TestMigrationRankBigint: migration 39 widens cards.rank on PostgreSQL and changes nothing on
// SQLite; down and up again keep every rank, and a rank past 32 bits is stored afterwards.
func TestMigrationRankBigint(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg)
	addRepo(t, s, repoA, "cmj/cardout")
	for range 3 {
		mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "t"})
	}
	mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "top", Place: "top"})
	mustMove(t, s, ka(3), core.Target{Before: ka(2)})
	want, order := ranks(t, s), keys(listed(t, s, repoA))
	s.Close()
	pg := backend == "postgres"
	if got := rankType(t, cfg); pg && got != "bigint" {
		t.Fatalf("rank type at version 39 = %q, want bigint", got)
	}

	if v, err := MigrateDownTo(ctx, cfg, 38); err != nil || v != 38 {
		t.Fatalf("MigrateDownTo = %d, %v", v, err)
	}
	if got := rankType(t, cfg); pg && got != "integer" {
		t.Fatalf("rank type at version 38 = %q, want integer", got)
	}

	s = openConfig(t, cfg)
	if v, err := s.SchemaVersion(ctx); err != nil || v != 39 {
		t.Fatalf("SchemaVersion = %d, %v", v, err)
	}
	if got := rankType(t, cfg); pg && got != "bigint" {
		t.Fatalf("rank type after up = %q, want bigint", got)
	}
	if got := ranks(t, s); !reflect.DeepEqual(got, want) {
		t.Fatalf("ranks after down and up = %v, want %v", got, want)
	}
	if got := keys(listed(t, s, repoA)); !slices.Equal(got, order) {
		t.Fatalf("order after down and up = %v, want %v", got, order)
	}
	big := int64(1) << 40
	if _, err := s.db.Exec(s.q("UPDATE cards SET rank = ? WHERE key = ?"), big, ka(1)); err != nil {
		t.Fatalf("a rank past 32 bits: %v", err)
	}
	c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "bottom"})
	if c.Rank != big+rankGap {
		t.Fatalf("bottom rank = %d, want %d", c.Rank, big+rankGap)
	}
}

// TestRankExtremes: ranks at the ends of int64, as a crafted board or a hand-edited database may
// hold them, never wrap around: a move past an end respaces, a new card at an end saturates, and
// a move between the two ends finds their midpoint.
func TestRankExtremes(t *testing.T) {
	s := fixture(t)
	setRanks(t, s, func(id int) int64 { return math.MaxInt64 - int64(8-id) })
	want := []string{ka(2), ka(3), ka(4), ka(5), ka(6), ka(7), ka(8), ka(1)}
	if m := mustMove(t, s, ka(1), core.Target{After: ka(8)}); !m.Respaced || !slices.Equal(keys(m.Cards), want) {
		t.Fatalf("move past the top of int64: respaced %v, order %v, want %v", m.Respaced, keys(m.Cards), want)
	}

	setRanks(t, s, func(id int) int64 { return math.MinInt64 + int64(id-1) })
	want = []string{ka(8), ka(1), ka(2), ka(3), ka(4), ka(5), ka(6), ka(7)}
	if m := mustMove(t, s, ka(8), core.Target{Before: ka(1)}); !m.Respaced || !slices.Equal(keys(m.Cards), want) {
		t.Fatalf("move past the bottom of int64: respaced %v, order %v, want %v", m.Respaced, keys(m.Cards), want)
	}

	setRanks(t, s, func(id int) int64 {
		if id < 5 {
			return math.MinInt64 + int64(id)
		}
		return math.MaxInt64 - int64(8-id)
	})
	m := mustMove(t, s, ka(8), core.Target{After: ka(4)})
	want = []string{ka(1), ka(2), ka(3), ka(4), ka(8), ka(5), ka(6), ka(7)}
	if m.Respaced || !slices.Equal(keys(m.Cards), want) {
		t.Fatalf("move between the ends of int64: respaced %v, order %v, want %v", m.Respaced, keys(m.Cards), want)
	}
	wantRanks(t, m.Cards)

	bottom := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "bottom"})
	setRanks(t, s, func(id int) int64 { return math.MinInt64 + int64(id-1) })
	top := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "top", Place: "top"})
	if bottom.Rank != math.MaxInt64 || top.Rank != math.MinInt64 {
		t.Fatalf("new cards at the ends of int64 ranked %d and %d", bottom.Rank, top.Rank)
	}
}
