package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	repoA = "3F9A1B2C"
	repoB = "A7C04E91"
)

var human = Actor{Kind: "human", Name: "local"}

func ka(id int) string { return fmt.Sprintf("CO-%s-%d", repoA, id) }
func kb(id int) string { return fmt.Sprintf("CO-%s-%d", repoB, id) }

func open(t *testing.T) *SQLite {
	t.Helper()
	tick := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		tick = tick.Add(time.Second)
		return tick
	}
	s, err := OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "cardout.db"), WithClock(clock))
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// fixture builds repo A:
//
//	1 epic
//	├─ 2 story ─ 3 task, 4 task, 5 bug
//	├─ 6 story ─ 7 task
//	└─ 8 task
//
// plus repo B with card 1, in rank order A1..A8.
func fixture(t *testing.T) *SQLite {
	t.Helper()
	s := open(t)
	ctx := context.Background()
	for _, r := range []NewRepo{{Hash: repoA, Name: "cmj/cardout"}, {Hash: repoB, Name: "cmj/wisdom"}} {
		if _, err := s.CreateRepo(ctx, r); err != nil {
			t.Fatalf("CreateRepo: %v", err)
		}
	}
	cards := []NewCard{
		{Type: "epic", Subject: "epic"},
		{Type: "story", Subject: "story 2", Parent: new(ka(1))},
		{Type: "task", Subject: "task 3", Parent: new(ka(2))},
		{Type: "task", Subject: "task 4", Parent: new(ka(2))},
		{Type: "bug", Subject: "bug 5", Parent: new(ka(2))},
		{Type: "story", Subject: "story 6", Parent: new(ka(1))},
		{Type: "task", Subject: "task 7", Parent: new(ka(6))},
		{Type: "task", Subject: "task 8", Parent: new(ka(1))},
	}
	for _, c := range cards {
		c.Repo = repoA
		mustCreate(t, s, c)
	}
	mustCreate(t, s, NewCard{Repo: repoB, Type: "task", Subject: "b1"})
	return s
}

func mustCreate(t *testing.T, s *SQLite, in NewCard) Card {
	t.Helper()
	c, err := s.CreateCard(context.Background(), in, human)
	if err != nil {
		t.Fatalf("CreateCard %+v: %v", in, err)
	}
	return c
}

func setStatus(t *testing.T, s *SQLite, key, status string) {
	t.Helper()
	if _, err := s.db.Exec("UPDATE cards SET status = ? WHERE key = ?", status, key); err != nil {
		t.Fatalf("setStatus: %v", err)
	}
}

func setPick(t *testing.T, s *SQLite, key string) {
	t.Helper()
	if _, err := s.db.Exec("UPDATE cards SET pick_at = 'x', pick_agent = 'claude' WHERE key = ?", key); err != nil {
		t.Fatalf("setPick: %v", err)
	}
}

func keys(cards []Card) []string {
	out := make([]string, len(cards))
	for i, c := range cards {
		out[i] = c.Key
	}
	return out
}

func wantCode(t *testing.T, err error, code Code) {
	t.Helper()
	if got := CodeOf(err); got != code {
		t.Fatalf("code = %q (err %v), want %q", got, err, code)
	}
}

func wantRanks(t *testing.T, cards []Card) {
	t.Helper()
	for i, c := range cards {
		if c.Rank != i {
			t.Fatalf("rank of %s = %d, want %d", c.Key, c.Rank, i)
		}
	}
}

func last(c Card) Event { return c.Activity[len(c.Activity)-1] }

func TestCodeOf(t *testing.T) {
	if CodeOf(fmt.Errorf("wrap: %w", &Error{Code: NotFound})) != NotFound {
		t.Fatal("wrapped code lost")
	}
	if CodeOf(errors.New("x")) != "" || CodeOf(nil) != "" {
		t.Fatal("non-store error has a code")
	}
}

func TestCreateRepo(t *testing.T) {
	s := open(t)
	ctx := context.Background()

	gen, err := s.CreateRepo(ctx, NewRepo{Name: "  zeta  "})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9A-F]{8}$`).MatchString(gen.Hash) || gen.Name != "zeta" || gen.NextID != 1 {
		t.Fatalf("generated repo = %+v", gen)
	}
	if _, err := s.CreateRepo(ctx, NewRepo{Hash: repoB, Name: "alpha"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRepo(ctx, NewRepo{Hash: repoA, Name: "alpha"}); err != nil {
		t.Fatal(err)
	}

	_, err = s.CreateRepo(ctx, NewRepo{Hash: repoA, Name: "again"})
	wantCode(t, err, Conflict)
	for _, h := range []string{"3f9a1b2c", "3F9A1B2", "3F9A1B2CD", "GGGGGGGG"} {
		_, err = s.CreateRepo(ctx, NewRepo{Hash: h, Name: "x"})
		wantCode(t, err, Invalid)
	}
	_, err = s.CreateRepo(ctx, NewRepo{Hash: "00000000", Name: "  "})
	wantCode(t, err, Invalid)

	repos, err := s.ListRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Repo{{repoA, "alpha", 1}, {repoB, "alpha", 1}, gen}
	if !slices.Equal(repos, want) {
		t.Fatalf("ListRepos = %+v, want %+v", repos, want)
	}
}

func TestListReposEmpty(t *testing.T) {
	repos, err := open(t).ListRepos(context.Background())
	if err != nil || repos == nil || len(repos) != 0 {
		t.Fatalf("ListRepos = %#v, %v", repos, err)
	}
}

func TestCreateCardNumbersKeysAndPlaces(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()

	bottom := mustCreate(t, s, NewCard{Repo: repoA, Type: "task", Subject: "  Add CSV button  "})
	if bottom.Key != ka(9) || bottom.ID != 9 || bottom.Subject != "Add CSV button" || bottom.Status != "initial" {
		t.Fatalf("bottom = %+v", bottom)
	}
	if bottom.AC == nil || len(bottom.AC) != 0 || bottom.Parent != nil || bottom.Pick != nil {
		t.Fatalf("defaults = %+v", bottom)
	}
	if len(bottom.Activity) != 1 || bottom.Activity[0].Kind != "created" || bottom.Activity[0].Text != "Created task" ||
		bottom.Activity[0].Actor != human {
		t.Fatalf("activity = %+v", bottom.Activity)
	}
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$`).MatchString(bottom.CreatedAt) ||
		bottom.UpdatedAt != bottom.Activity[0].At {
		t.Fatalf("timestamps = %s %s", bottom.CreatedAt, bottom.UpdatedAt)
	}

	top := mustCreate(t, s, NewCard{Repo: repoA, Type: "bug", Subject: "Top bug", Place: "top", Summary: "s", AC: []string{"a"}})
	if top.Key != ka(10) || top.Summary != "s" || !slices.Equal(top.AC, []string{"a"}) {
		t.Fatalf("top = %+v", top)
	}
	if other := mustCreate(t, s, NewCard{Repo: repoB, Type: "task", Subject: "B"}); other.Key != kb(2) {
		t.Fatalf("other key = %s", other.Key)
	}

	list, err := s.ListCards(ctx, CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	if list[0].Key != top.Key || list[len(list)-1].Key != bottom.Key {
		t.Fatalf("order = %v", keys(list))
	}
	wantRanks(t, list)
	repos, _ := s.ListRepos(ctx)
	if repos[0].NextID != 11 || repos[1].NextID != 3 {
		t.Fatalf("nextIds = %+v", repos)
	}
}

func TestCreateCardValidates(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	cases := []struct {
		in   NewCard
		code Code
	}{
		{NewCard{Repo: repoA, Type: "task", Subject: "  "}, Invalid},
		{NewCard{Repo: repoA, Type: "chore", Subject: "x"}, Invalid},
		{NewCard{Repo: repoA, Type: "task", Subject: "x", Place: "middle"}, Invalid},
		{NewCard{Repo: "00000000", Type: "task", Subject: "x"}, Invalid},
		{NewCard{Repo: repoA, Type: "task", Subject: "x", Parent: new(ka(99))}, NotFound},
		{NewCard{Repo: repoA, Type: "task", Subject: "x", Parent: new(kb(1))}, CrossRepo},
	}
	for _, c := range cases {
		_, err := s.CreateCard(ctx, c.in, human)
		wantCode(t, err, c.code)
	}
	repos, _ := s.ListRepos(ctx)
	if repos[0].NextID != 9 {
		t.Fatalf("nextId = %d, want 9", repos[0].NextID)
	}
}

func TestCreateCardParallelHasNoDuplicateKeys(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	const n = 40
	var wg sync.WaitGroup
	got := make([]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			c, err := s.CreateCard(ctx, NewCard{Repo: repoA, Type: "task", Subject: fmt.Sprintf("p%d", i)}, human)
			got[i], errs[i] = c.Key, err
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(got)
	if len(slices.Compact(slices.Clone(got))) != n {
		t.Fatalf("duplicate keys: %v", got)
	}
	list, err := s.ListCards(ctx, CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 8+n {
		t.Fatalf("len = %d", len(list))
	}
	wantRanks(t, list)
	repos, _ := s.ListRepos(ctx)
	if repos[0].NextID != 9+n {
		t.Fatalf("nextId = %d", repos[0].NextID)
	}
}

func TestMoveCardReorders(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	beforeB, _ := s.ListCards(ctx, CardFilter{Repo: repoB})

	list, err := s.MoveCard(ctx, ka(7), Target{Before: ka(3)}, human)
	if err != nil {
		t.Fatal(err)
	}
	order := keys(list)
	if slices.Index(order, ka(7))+1 != slices.Index(order, ka(3)) {
		t.Fatalf("order = %v", order)
	}
	wantRanks(t, list)
	again, _ := s.ListCards(ctx, CardFilter{Repo: repoA})
	if !slices.Equal(keys(again), order) {
		t.Fatalf("listed %v, moved %v", keys(again), order)
	}
	moved, _ := s.GetCard(ctx, ka(7))
	if e := last(moved); e.Kind != "reorder" || e.Text != "Moved before "+ka(3) || moved.UpdatedAt != e.At {
		t.Fatalf("event = %+v", e)
	}

	list, err = s.MoveCard(ctx, ka(1), Target{After: ka(8)}, human)
	if err != nil {
		t.Fatal(err)
	}
	if list[len(list)-1].Key != ka(1) || last(list[len(list)-1]).Text != "Moved after "+ka(8) {
		t.Fatalf("order = %v", keys(list))
	}
	afterB, _ := s.ListCards(ctx, CardFilter{Repo: repoB})
	if !slices.Equal(keys(afterB), keys(beforeB)) || afterB[0].Rank != 0 {
		t.Fatalf("repo B changed: %v", keys(afterB))
	}
}

func TestMoveCardRejectsBadTargets(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	cases := []struct {
		key  string
		to   Target
		code Code
	}{
		{ka(1), Target{Before: kb(1)}, CrossRepo},
		{ka(1), Target{}, Invalid},
		{ka(1), Target{Before: ka(2), After: ka(3)}, Invalid},
		{ka(1), Target{Before: ka(1)}, Invalid},
		{ka(1), Target{Before: ka(99)}, NotFound},
		{ka(99), Target{Before: ka(1)}, NotFound},
	}
	for _, c := range cases {
		_, err := s.MoveCard(ctx, c.key, c.to, human)
		wantCode(t, err, c.code)
	}
}

func TestListCardsFiltersAndCounts(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(6), "merged")
	setStatus(t, s, ka(7), "merged")
	setStatus(t, s, ka(5), "blocked")

	merged, err := s.ListCards(ctx, CardFilter{Repo: repoA, Status: []string{"merged"}})
	if err != nil || !slices.Equal(keys(merged), []string{ka(6), ka(7)}) {
		t.Fatalf("merged = %v, %v", keys(merged), err)
	}
	mixed, _ := s.ListCards(ctx, CardFilter{Repo: repoA, Status: []string{"blocked", "initial"}, Type: []string{"bug", "epic"}})
	if !slices.Equal(keys(mixed), []string{ka(1), ka(5)}) {
		t.Fatalf("mixed = %v", keys(mixed))
	}
	none, _ := s.ListCards(ctx, CardFilter{Repo: repoA, Status: []string{"closed"}})
	if none == nil || len(none) != 0 {
		t.Fatalf("none = %#v", none)
	}

	_, err = s.ListCards(ctx, CardFilter{})
	wantCode(t, err, Invalid)
	_, err = s.ListCards(ctx, CardFilter{Repo: repoA, Status: []string{"bogus"}})
	wantCode(t, err, Invalid)
	_, err = s.ListCards(ctx, CardFilter{Repo: repoA, Type: []string{"chore"}})
	wantCode(t, err, Invalid)

	counts, err := s.Counts(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, st := range Statuses {
		n, ok := counts[st]
		if !ok {
			t.Fatalf("status %s missing", st)
		}
		total += n
	}
	if len(counts) != len(Statuses) || counts["merged"] != 2 || counts["blocked"] != 1 || total != 8 {
		t.Fatalf("counts = %v", counts)
	}
	_, err = s.Counts(ctx, "00000000")
	wantCode(t, err, Invalid)
}

func TestTreeAndAncestors(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	childKeys := func(n Node) []string {
		out := []string{}
		for _, c := range n.Children {
			out = append(out, c.Card.Key)
		}
		return out
	}

	tree, err := s.Tree(ctx, ka(1))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(childKeys(tree), []string{ka(2), ka(6), ka(8)}) {
		t.Fatalf("children = %v", childKeys(tree))
	}
	if !slices.Equal(childKeys(tree.Children[0]), []string{ka(3), ka(4), ka(5)}) {
		t.Fatalf("grandchildren = %v", childKeys(tree.Children[0]))
	}
	if leaf := tree.Children[2]; leaf.Children == nil || len(leaf.Children) != 0 {
		t.Fatalf("leaf children = %#v", leaf.Children)
	}
	if _, err := s.MoveCard(ctx, ka(5), Target{Before: ka(3)}, human); err != nil {
		t.Fatal(err)
	}
	story, _ := s.Tree(ctx, ka(2))
	if !slices.Equal(childKeys(story), []string{ka(5), ka(3), ka(4)}) {
		t.Fatalf("story children = %v", childKeys(story))
	}

	anc, err := s.Ancestors(ctx, ka(3))
	if err != nil || !slices.Equal(keys(anc), []string{ka(1), ka(2)}) {
		t.Fatalf("ancestors = %v, %v", keys(anc), err)
	}
	if root, _ := s.Ancestors(ctx, ka(1)); root == nil || len(root) != 0 {
		t.Fatalf("root ancestors = %#v", root)
	}
	_, err = s.GetCard(ctx, ka(99))
	wantCode(t, err, NotFound)
	_, err = s.Tree(ctx, ka(99))
	wantCode(t, err, NotFound)
	_, err = s.Ancestors(ctx, ka(99))
	wantCode(t, err, NotFound)
}

func TestCloseCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(3), "verifying")
	setPick(t, s, ka(3))
	if c, _ := s.GetCard(ctx, ka(3)); c.Pick == nil || c.Pick.Agent != "claude" {
		t.Fatalf("pick fixture = %+v", c.Pick)
	}

	card, err := s.CloseCard(ctx, ka(3), "  Superseded by PR #20 ", human)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Status != "closed" || card.Pick != nil || card.UpdatedAt != e.At {
		t.Fatalf("card = %+v", card)
	}
	if e.Kind != "close" || e.From != "verifying" || e.To != "closed" || e.Text != "Superseded by PR #20" {
		t.Fatalf("event = %+v", e)
	}

	setStatus(t, s, ka(6), "merged")
	_, err = s.CloseCard(ctx, ka(6), "no", human)
	wantCode(t, err, Forbidden)
	_, err = s.CloseCard(ctx, ka(3), "no", human)
	wantCode(t, err, Forbidden)
	_, err = s.CloseCard(ctx, ka(4), " ", human)
	wantCode(t, err, Invalid)
	_, err = s.CloseCard(ctx, ka(99), "x", human)
	wantCode(t, err, NotFound)
}

func TestUnblock(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(5), "blocked")
	setPick(t, s, ka(5))

	for _, to := range []string{"merged", "blocked", "bogus"} {
		_, err := s.Unblock(ctx, ka(5), to, "x", human)
		wantCode(t, err, Invalid)
	}
	_, err := s.Unblock(ctx, ka(5), "planning", "", human)
	wantCode(t, err, Invalid)
	_, err = s.Unblock(ctx, ka(4), "planning", "x", human)
	wantCode(t, err, Forbidden)
	_, err = s.Unblock(ctx, ka(99), "planning", "x", human)
	wantCode(t, err, NotFound)

	card, err := s.Unblock(ctx, ka(5), "planning", "Only #/ paths are allowed", human)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Status != "planning" || card.Pick != nil || e.Kind != "status" || e.From != "blocked" || e.To != "planning" ||
		e.Actor != human {
		t.Fatalf("card = %+v, event = %+v", card, e)
	}
}

func TestComment(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	card, err := s.Comment(ctx, ka(8), " Use RFC 4180 quoting ", human)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if e.Kind != "comment" || e.Text != "Use RFC 4180 quoting" || card.UpdatedAt != e.At || e.From != "" || e.To != "" {
		t.Fatalf("event = %+v", e)
	}
	_, err = s.Comment(ctx, ka(8), "", human)
	wantCode(t, err, Invalid)
	_, err = s.Comment(ctx, ka(99), "x", human)
	wantCode(t, err, NotFound)
}

func TestUpdateCardEdits(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	before, _ := s.GetCard(ctx, ka(4))

	card, err := s.UpdateCard(ctx, ka(4), CardPatch{
		Subject:   new("  New subject "),
		Summary:   new("why"),
		AC:        new([]string{"one", "two"}),
		Type:      new("bug"),
		SetParent: true,
		Parent:    new(ka(6)),
	}, human)
	if err != nil {
		t.Fatal(err)
	}
	if card.Subject != "New subject" || card.Summary != "why" || !slices.Equal(card.AC, []string{"one", "two"}) ||
		card.Type != "bug" || *card.Parent != ka(6) || card.Rank != before.Rank {
		t.Fatalf("card = %+v", card)
	}
	var texts []string
	for _, e := range card.Activity[len(before.Activity):] {
		if e.Kind != "edit" || e.At != card.UpdatedAt {
			t.Fatalf("event = %+v", e)
		}
		texts = append(texts, e.Text)
	}
	want := []string{"Changed subject", "Changed summary", "Changed ac", "Changed type", "Changed parent"}
	if !slices.Equal(texts, want) {
		t.Fatalf("texts = %v", texts)
	}
	tree, _ := s.Tree(ctx, ka(6))
	if len(tree.Children) != 2 {
		t.Fatalf("story 6 children = %d", len(tree.Children))
	}

	same, err := s.UpdateCard(ctx, ka(4), CardPatch{Subject: new("New subject"), Type: new("bug"), SetParent: true, Parent: new(ka(6))}, human)
	if err != nil || len(same.Activity) != len(card.Activity) || same.UpdatedAt != card.UpdatedAt {
		t.Fatalf("no-op patch = %+v, %v", same, err)
	}

	cleared, err := s.UpdateCard(ctx, ka(4), CardPatch{SetParent: true, AC: new([]string(nil))}, human)
	if err != nil || cleared.Parent != nil || cleared.AC == nil || len(cleared.AC) != 0 ||
		len(cleared.Activity) != len(card.Activity)+2 {
		t.Fatalf("cleared = %+v, %v", cleared, err)
	}
}

func TestUpdateCardRejects(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(7), "closed")
	setStatus(t, s, ka(8), "merged")
	cases := []struct {
		key  string
		p    CardPatch
		code Code
	}{
		{ka(99), CardPatch{}, NotFound},
		{ka(7), CardPatch{Summary: new("x")}, Forbidden},
		{ka(8), CardPatch{Summary: new("x")}, Forbidden},
		{ka(3), CardPatch{Subject: new("  ")}, Invalid},
		{ka(3), CardPatch{Type: new("chore")}, Invalid},
		{ka(3), CardPatch{SetParent: true, Parent: new(ka(99))}, NotFound},
		{ka(3), CardPatch{SetParent: true, Parent: new(kb(1))}, CrossRepo},
		{ka(3), CardPatch{SetParent: true, Parent: new(ka(3))}, Invalid},
		{ka(1), CardPatch{SetParent: true, Parent: new(ka(3))}, Invalid},
		{ka(2), CardPatch{SetParent: true, Parent: new(ka(5))}, Invalid},
	}
	for _, c := range cases {
		_, err := s.UpdateCard(ctx, c.key, c.p, human)
		wantCode(t, err, c.code)
	}
	c3, _ := s.GetCard(ctx, ka(3))
	if c3.Subject != "task 3" || len(c3.Activity) != 1 {
		t.Fatalf("rejected patches changed card: %+v", c3)
	}
}

func TestReopenKeepsData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRepo(ctx, NewRepo{Hash: repoA, Name: "a"}); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, s, NewCard{Repo: repoA, Type: "task", Subject: "x"})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	card, err := again.GetCard(ctx, ka(1))
	if err != nil || card.Subject != "x" {
		t.Fatalf("card = %+v, %v", card, err)
	}
	var fk int
	if err := again.db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
	var mode string
	if err := again.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %s, %v", mode, err)
	}
}

func TestOpenEscapesPath(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "a?b#c%25d e")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "card?out#.db")
	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRepo(ctx, NewRepo{Hash: repoA, Name: "a"}); err != nil {
		t.Fatal(err)
	}
	var fk int
	if err := s.db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("db not at the literal path: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(dir))
	if len(entries) != 1 {
		t.Fatalf("stray files next to dir: %v", entries)
	}
}

func TestOpenCreatesPrivateFiles(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.CreateRepo(ctx, NewRepo{Hash: repoA, Name: "a"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("%s mode = %o, want 600", filepath.Base(p), mode)
		}
	}
}

func TestOpenKeepsExistingFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cardout.db")
	if err := os.WriteFile(path, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	s, err := OpenSQLite(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o640 {
		t.Fatalf("mode = %o, want 640", mode)
	}
}

func TestSchemaVersion(t *testing.T) {
	s := open(t)
	v, err := s.SchemaVersion(context.Background())
	if err != nil || v < 1 {
		t.Fatalf("SchemaVersion = %d, %v", v, err)
	}
}

func TestTextLimits(t *testing.T) {
	ctx := context.Background()
	text := func(n int) string { return " " + strings.Repeat("é", n) + " " }
	list := func(n, each int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = text(each)
		}
		return out
	}
	type check struct {
		name string
		run  func(t *testing.T, s *SQLite, over bool) error
	}
	n := func(over bool, limit int) int {
		if over {
			return limit + 1
		}
		return limit
	}
	checks := []check{
		{"repo name", func(t *testing.T, s *SQLite, over bool) error {
			_, err := s.CreateRepo(ctx, NewRepo{Hash: "0000000F", Name: text(n(over, MaxRepoName))})
			return err
		}},
		{"create subject", func(t *testing.T, s *SQLite, over bool) error {
			_, err := s.CreateCard(ctx, NewCard{Repo: repoA, Type: "task", Subject: text(n(over, MaxSubject))}, human)
			return err
		}},
		{"create summary", func(t *testing.T, s *SQLite, over bool) error {
			_, err := s.CreateCard(ctx, NewCard{Repo: repoA, Type: "task", Subject: "x", Summary: text(n(over, MaxSummary))}, human)
			return err
		}},
		{"create ac items", func(t *testing.T, s *SQLite, over bool) error {
			_, err := s.CreateCard(ctx, NewCard{Repo: repoA, Type: "task", Subject: "x", AC: list(n(over, MaxACItems), 1)}, human)
			return err
		}},
		{"create ac item", func(t *testing.T, s *SQLite, over bool) error {
			_, err := s.CreateCard(ctx, NewCard{Repo: repoA, Type: "task", Subject: "x", AC: list(2, n(over, MaxACItem))}, human)
			return err
		}},
		{"patch subject", func(t *testing.T, s *SQLite, over bool) error {
			_, err := s.UpdateCard(ctx, ka(3), CardPatch{Subject: new(text(n(over, MaxSubject)))}, human)
			return err
		}},
		{"patch summary", func(t *testing.T, s *SQLite, over bool) error {
			_, err := s.UpdateCard(ctx, ka(3), CardPatch{Summary: new(text(n(over, MaxSummary)))}, human)
			return err
		}},
		{"patch ac items", func(t *testing.T, s *SQLite, over bool) error {
			ac := list(n(over, MaxACItems), 1)
			_, err := s.UpdateCard(ctx, ka(3), CardPatch{AC: &ac}, human)
			return err
		}},
		{"patch ac item", func(t *testing.T, s *SQLite, over bool) error {
			ac := list(2, n(over, MaxACItem))
			_, err := s.UpdateCard(ctx, ka(3), CardPatch{AC: &ac}, human)
			return err
		}},
		{"comment", func(t *testing.T, s *SQLite, over bool) error {
			_, err := s.Comment(ctx, ka(3), text(n(over, MaxEventText)), human)
			return err
		}},
		{"close", func(t *testing.T, s *SQLite, over bool) error {
			_, err := s.CloseCard(ctx, ka(3), text(n(over, MaxEventText)), human)
			return err
		}},
		{"unblock", func(t *testing.T, s *SQLite, over bool) error {
			setStatus(t, s, ka(3), "blocked")
			_, err := s.Unblock(ctx, ka(3), "processing", text(n(over, MaxEventText)), human)
			return err
		}},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			if err := c.run(t, fixture(t), false); err != nil {
				t.Fatalf("at limit: %v", err)
			}
			s := fixture(t)
			wantCode(t, c.run(t, s, true), Invalid)
			c3, _ := s.GetCard(ctx, ka(3))
			if len(c3.Activity) != 1 {
				t.Fatalf("rejected write logged activity: %+v", c3.Activity)
			}
		})
	}
}
