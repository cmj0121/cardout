package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
)

const (
	repoA = "3F9A1B2C"
	repoB = "A7C04E91"
)

var human = Actor{Kind: "human", Name: "local"}

func ka(id int) string { return fmt.Sprintf("CO-%s-%d", repoA, id) }
func kb(id int) string { return fmt.Sprintf("CO-%s-%d", repoB, id) }

// testClock ticks one second per reading and can jump ahead.
type testClock struct {
	mu   sync.Mutex
	tick time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick = c.tick.Add(time.Second)
	return c.tick
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick = c.tick.Add(d)
}

func open(t *testing.T) *SQLite {
	s, _ := openClock(t)
	return s
}

func openClock(t *testing.T) (*SQLite, *testClock) {
	t.Helper()
	clock := &testClock{tick: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	s, err := OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "cardout.db"), WithClock(clock.now))
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s, clock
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
	s, _ := fixtureClock(t)
	return s
}

func fixtureClock(t *testing.T) (*SQLite, *testClock) {
	t.Helper()
	s, clock := openClock(t)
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
	return s, clock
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
	if _, err := s.db.Exec("UPDATE cards SET pick_at = 'x', pick_agent = 'claude', lease_at = '2026-12-01T00:00:00.000Z' WHERE key = ?", key); err != nil {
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
	mixed, _ := s.ListCards(ctx, CardFilter{Repo: repoA, Status: []string{"blocked", "processing"}, Type: []string{"bug", "epic"}})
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

	setStatus(t, s, ka(7), "merged")
	_, err = s.CloseCard(ctx, ka(7), "no", human)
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

func TestUpdateCardLinks(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	before, _ := s.GetCard(ctx, ka(1))
	card, err := s.UpdateCard(ctx, ka(1), CardPatch{
		SetBranch: true, Branch: new(" feat/board-1.2 "),
		SetPR: true, PR: new("https://github.com/cmj/cardout/pull/7"),
	}, human)
	if err != nil {
		t.Fatal(err)
	}
	if card.Branch == nil || *card.Branch != "feat/board-1.2" || card.PR == nil || *card.PR != "https://github.com/cmj/cardout/pull/7" {
		t.Fatalf("card = %+v", card)
	}
	var texts []string
	for _, e := range card.Activity[len(before.Activity):] {
		if e.Kind != "edit" {
			t.Fatalf("event = %+v", e)
		}
		texts = append(texts, e.Text)
	}
	want := []string{"Branch set to feat/board-1.2", "Pull request set to https://github.com/cmj/cardout/pull/7"}
	if !slices.Equal(texts, want) {
		t.Fatalf("texts = %v", texts)
	}

	same, err := s.UpdateCard(ctx, ka(1), CardPatch{SetBranch: true, Branch: new("feat/board-1.2")}, human)
	if err != nil || len(same.Activity) != len(card.Activity) {
		t.Fatalf("no-op patch = %+v, %v", same, err)
	}

	cleared, err := s.UpdateCard(ctx, ka(1), CardPatch{SetBranch: true, SetPR: true}, human)
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Branch != nil || cleared.PR != nil {
		t.Fatalf("cleared = %+v", cleared)
	}
	texts = nil
	for _, e := range cleared.Activity[len(card.Activity):] {
		texts = append(texts, e.Text)
	}
	if !slices.Equal(texts, []string{"Branch cleared", "Pull request cleared"}) {
		t.Fatalf("texts = %v", texts)
	}
}

func TestLinkValidation(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)
	badBranches := []string{"", "  ", "-feat", "feat..x", "feat x", "feat~1", "fe@t", strings.Repeat("b", MaxBranch+1)}
	badPRs := []string{"", "github.com/x/y/pull/1", "ftp://github.com/x", "https://", "javascript:alert(1)", "http://%zz",
		"https://github.com/" + strings.Repeat("p", MaxPR)}
	for _, b := range badBranches {
		_, err := s.UpdateCard(ctx, ka(3), CardPatch{SetBranch: true, Branch: new(b)}, human)
		wantCode(t, err, Invalid)
		_, err = s.LinkCard(ctx, ka(3), new(b), nil, agentA)
		wantCode(t, err, Invalid)
	}
	for _, p := range badPRs {
		_, err := s.UpdateCard(ctx, ka(3), CardPatch{SetPR: true, PR: new(p)}, human)
		wantCode(t, err, Invalid)
		_, err = s.LinkCard(ctx, ka(3), nil, new(p), agentA)
		wantCode(t, err, Invalid)
	}
	if _, err := s.UpdateCard(ctx, ka(3), CardPatch{SetBranch: true, Branch: new(strings.Repeat("b", MaxBranch))}, human); err != nil {
		t.Fatalf("branch at the limit: %v", err)
	}
	if c, _ := s.GetCard(ctx, ka(3)); len(c.Activity) != 4 {
		t.Fatalf("rejected links logged activity: %+v", c.Activity)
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

func TestMigrationKeepsPickLease(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	fsys, err := fs.Sub(migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Format(timeLayout)
	if _, err := db.Exec("INSERT INTO repos (hash, name, next_id) VALUES (?, 'a', 2)", repoA); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO cards (key, repo, id, type, status, subject, rank, pick_at, pick_agent, created_at, updated_at) VALUES (?, ?, 1, 'task', 'processing', 'x', 0, ?, 'claude', ?, ?)",
		ka(1), repoA, at, at, at); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	card, err := s.GetCard(ctx, ka(1))
	if err != nil {
		t.Fatal(err)
	}
	if card.Pick == nil || card.Pick.At != at || card.Pick.Agent != "claude" {
		t.Fatalf("pick = %+v", card.Pick)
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

var (
	agentA = Actor{Kind: "agent", Name: "claude"}
	agentB = Actor{Kind: "agent", Name: "codex"}
)

func giveAC(t *testing.T, s *SQLite, key string) {
	t.Helper()
	if _, err := s.UpdateCard(context.Background(), key, CardPatch{AC: &[]string{"works"}}, human); err != nil {
		t.Fatalf("giveAC: %v", err)
	}
}

func mustPick(t *testing.T, s *SQLite, key string, by Actor) Card {
	t.Helper()
	c, err := s.PickCard(context.Background(), key, by)
	if err != nil {
		t.Fatalf("PickCard %s: %v", key, err)
	}
	return c
}

func plusMinutes(t *testing.T, at string, m int) string {
	t.Helper()
	ts, err := time.Parse(timeLayout, at)
	if err != nil {
		t.Fatal(err)
	}
	return ts.Add(time.Duration(m) * time.Minute).Format(timeLayout)
}

func syncRules(t *testing.T, s *SQLite, yaml string) Rules {
	t.Helper()
	_, r, err := s.SyncRules(context.Background(), []byte(yaml), agentA)
	if err != nil {
		t.Fatalf("SyncRules: %v", err)
	}
	return r
}

func TestPickCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))

	card, err := s.PickCard(ctx, ka(3), Actor{Kind: "agent", Name: "  claude "})
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Pick == nil || card.Pick.Agent != "claude" || card.Pick.At != e.At || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("pick = %+v, event = %+v", card.Pick, e)
	}
	if card.Status != "initial" || e.Kind != "pick" || e.Actor != agentA || card.UpdatedAt != e.At {
		t.Fatalf("card = %+v, event = %+v", card, e)
	}
	_, err = s.PickCard(ctx, ka(3), agentB)
	wantCode(t, err, Conflict)
	_, err = s.PickCard(ctx, ka(3), agentA)
	wantCode(t, err, Conflict)

	_, err = s.PickCard(ctx, ka(1), agentA)
	wantCode(t, err, Forbidden)
	_, err = s.PickCard(ctx, ka(2), agentA)
	wantCode(t, err, Forbidden)
	for _, st := range []string{"merged", "closed", "blocked"} {
		setStatus(t, s, ka(4), st)
		_, err = s.PickCard(ctx, ka(4), agentA)
		wantCode(t, err, Forbidden)
	}
	for _, st := range []string{"planning", "processing", "verifying"} {
		setStatus(t, s, ka(5), st)
		c := mustPick(t, s, ka(5), agentA)
		if c.Status != st || c.Pick == nil {
			t.Fatalf("%s: card = %+v", st, c)
		}
		if _, err := s.ReleaseCard(ctx, ka(5), "", agentA); err != nil {
			t.Fatal(err)
		}
	}

	for _, by := range []Actor{human, {Kind: "agent"}, {Kind: "agent", Name: " "}, {Kind: "agent", Name: strings.Repeat("a", MaxAgentName+1)}} {
		_, err = s.PickCard(ctx, ka(8), by)
		wantCode(t, err, Invalid)
	}
	mustPick(t, s, ka(8), Actor{Kind: "agent", Name: strings.Repeat("é", MaxAgentName)})
	_, err = s.PickCard(ctx, ka(99), agentA)
	wantCode(t, err, NotFound)
}

func TestPickMissingACBlocks(t *testing.T) {
	s := fixture(t)

	card := mustPick(t, s, ka(3), agentA)
	e := last(card)
	if card.Status != "blocked" || card.Pick != nil {
		t.Fatalf("card = %+v", card)
	}
	if e.Kind != "block" || e.From != "initial" || e.To != "blocked" || e.Text != "missing acceptance criteria" || e.Actor != agentA {
		t.Fatalf("event = %+v", e)
	}

	setStatus(t, s, ka(4), "planning")
	if c := mustPick(t, s, ka(4), agentA); c.Status != "planning" || c.Pick == nil {
		t.Fatalf("planning card without AC = %+v", c)
	}

	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nblocked:\n  on_missing_ac: false\n")
	if c := mustPick(t, s, ka(5), agentA); c.Status != "initial" || c.Pick == nil {
		t.Fatalf("on_missing_ac false = %+v", c)
	}
}

func TestHolderOnly(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)
	setStatus(t, s, ka(3), "verifying")

	refused := map[string]func(by Actor) error{
		"status":  func(by Actor) error { _, err := s.SetStatus(ctx, ka(3), "processing", "x", by); return err },
		"comment": func(by Actor) error { _, err := s.Comment(ctx, ka(3), "x", by); return err },
		"block":   func(by Actor) error { _, err := s.BlockCard(ctx, ka(3), "x", by); return err },
		"close":   func(by Actor) error { _, err := s.CloseCard(ctx, ka(3), "x", by); return err },
		"release": func(by Actor) error { _, err := s.ReleaseCard(ctx, ka(3), "", by); return err },
		"renew":   func(by Actor) error { _, err := s.RenewCard(ctx, ka(3), by); return err },
		"fail":    func(by Actor) error { _, err := s.FailVerify(ctx, ka(3), "x", by); return err },
		"pass":    func(by Actor) error { _, err := s.PassCard(ctx, ka(3), "x", by); return err },
		"link":    func(by Actor) error { _, err := s.LinkCard(ctx, ka(3), new("feat/x"), nil, by); return err },
	}
	for name, run := range refused {
		wantCode(t, run(agentB), Forbidden)
		if c, _ := s.GetCard(ctx, ka(3)); c.Status != "verifying" || c.Pick == nil || c.Pick.Agent != "claude" {
			t.Fatalf("%s by non-holder changed the card: %+v", name, c)
		}
	}
	_, err := s.Comment(ctx, ka(8), "x", agentA)
	wantCode(t, err, Forbidden)

	before, _ := s.GetCard(ctx, ka(3))
	card, err := s.Comment(ctx, ka(3), "looks fine", human)
	if err != nil {
		t.Fatal(err)
	}
	if card.Pick.LeaseUntil != before.Pick.LeaseUntil {
		t.Fatalf("human comment renewed the lease: %s -> %s", before.Pick.LeaseUntil, card.Pick.LeaseUntil)
	}
	card, err = s.Comment(ctx, ka(3), " progress ", agentA)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if e.Kind != "comment" || e.Text != "progress" || e.Actor != agentA || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("agent comment = %+v, pick = %+v", e, card.Pick)
	}
}

func TestSetStatusMoves(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)

	_, err := s.SetStatus(ctx, ka(3), "verifying", "skip", agentA)
	wantCode(t, err, Invalid)
	_, err = s.SetStatus(ctx, ka(3), "planning", " ", agentA)
	wantCode(t, err, Invalid)

	for _, step := range [][2]string{{"initial", "planning"}, {"planning", "processing"}, {"processing", "verifying"}, {"verifying", "processing"}} {
		card, err := s.SetStatus(ctx, ka(3), step[1], "to "+step[1], agentA)
		if err != nil {
			t.Fatalf("%v: %v", step, err)
		}
		e := last(card)
		if card.Status != step[1] || e.Kind != "status" || e.From != step[0] || e.To != step[1] || e.Text != "to "+step[1] {
			t.Fatalf("%v: card = %+v, event = %+v", step, card, e)
		}
		if card.Pick == nil || card.Pick.Agent != "claude" || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) || card.UpdatedAt != e.At {
			t.Fatalf("%v: pick = %+v", step, card.Pick)
		}
	}
	for _, to := range []string{"merged", "closed", "blocked", "initial", "bogus"} {
		_, err = s.SetStatus(ctx, ka(3), to, "x", agentA)
		wantCode(t, err, Invalid)
	}
}

func TestLeaseExpiry(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)
	if _, err := s.SetStatus(ctx, ka(3), "planning", "plan", agentA); err != nil {
		t.Fatal(err)
	}

	clock.advance(30 * time.Minute)
	card, err := s.GetCard(ctx, ka(3))
	if err != nil {
		t.Fatal(err)
	}
	if card.Pick != nil || card.Status != "planning" {
		t.Fatalf("expired card = %+v", card)
	}
	list, _ := s.ListCards(ctx, CardFilter{Repo: repoA})
	if list[2].Key != ka(3) || list[2].Pick != nil {
		t.Fatalf("listed = %+v", list[2])
	}
	_, err = s.SetStatus(ctx, ka(3), "processing", "late", agentA)
	wantCode(t, err, Forbidden)
	if _, err := s.Comment(ctx, ka(3), "ping", human); err != nil {
		t.Fatal(err)
	}
	var agent sql.NullString
	if err := s.db.QueryRow("SELECT pick_agent FROM cards WHERE key = ?", ka(3)).Scan(&agent); err != nil || agent.Valid {
		t.Fatalf("pick_agent after write = %v, %v", agent, err)
	}

	if c := mustPick(t, s, ka(3), agentB); c.Pick.Agent != "codex" || c.Status != "planning" {
		t.Fatalf("repick = %+v", c)
	}
}

func TestRenewCard(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)

	clock.advance(20 * time.Minute)
	card, err := s.RenewCard(ctx, ka(3), agentA)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if e.Kind != "renew" || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("event = %+v, pick = %+v", e, card.Pick)
	}
	clock.advance(20 * time.Minute)
	if c, _ := s.GetCard(ctx, ka(3)); c.Pick == nil {
		t.Fatal("renewed lease expired early")
	}
	clock.advance(10 * time.Minute)
	if c, _ := s.GetCard(ctx, ka(3)); c.Pick != nil {
		t.Fatalf("lease outlived handle time: %+v", c.Pick)
	}

	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nhandle_time: 5m\n")
	giveAC(t, s, ka(4))
	mustPick(t, s, ka(4), agentA)
	clock.advance(5 * time.Minute)
	if c, _ := s.GetCard(ctx, ka(4)); c.Pick != nil {
		t.Fatalf("synced handle time ignored: %+v", c.Pick)
	}
}

func TestLinkCard(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)

	_, err := s.LinkCard(ctx, ka(3), nil, nil, agentA)
	wantCode(t, err, Invalid)
	_, err = s.LinkCard(ctx, ka(3), new("feat/x"), nil, human)
	wantCode(t, err, Invalid)

	clock.advance(20 * time.Minute)
	card, err := s.LinkCard(ctx, ka(3), new(" feat/x "), nil, agentA)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if e.Kind != "link" || e.Text != "Branch set to feat/x" || e.Actor != agentA ||
		card.Branch == nil || *card.Branch != "feat/x" || card.PR != nil || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("event = %+v, card = %+v", e, card)
	}

	card, err = s.LinkCard(ctx, ka(3), nil, new("https://github.com/cmj/cardout/pull/7"), agentA)
	if err != nil {
		t.Fatal(err)
	}
	e = last(card)
	if e.Kind != "link" || e.Text != "Pull request set to https://github.com/cmj/cardout/pull/7" ||
		*card.Branch != "feat/x" || card.PR == nil || *card.PR != "https://github.com/cmj/cardout/pull/7" {
		t.Fatalf("event = %+v, card = %+v", e, card)
	}
}

func TestFailVerify(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)
	_, err := s.FailVerify(ctx, ka(3), "x", agentA)
	wantCode(t, err, Invalid)
	setStatus(t, s, ka(3), "verifying")
	_, err = s.FailVerify(ctx, ka(3), "", agentA)
	wantCode(t, err, Invalid)

	for i := 1; i <= 3; i++ {
		card, err := s.FailVerify(ctx, ka(3), fmt.Sprintf("fail %d", i), agentA)
		if err != nil {
			t.Fatal(err)
		}
		e := last(card)
		want := "processing"
		if i == 3 {
			want = "blocked"
		}
		if card.Status != want || card.VerifyFailures != i || e.Kind != "fail" || e.From != "verifying" || e.To != want {
			t.Fatalf("fail %d: card = %+v, event = %+v", i, card, e)
		}
		if (card.Pick == nil) != (i == 3) {
			t.Fatalf("fail %d: pick = %+v", i, card.Pick)
		}
		if i < 3 {
			if _, err := s.SetStatus(ctx, ka(3), "verifying", "retry", agentA); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPassCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)
	_, err := s.PassCard(ctx, ka(3), "ok", agentA)
	wantCode(t, err, Invalid)
	setStatus(t, s, ka(3), "verifying")

	card, err := s.PassCard(ctx, ka(3), "all green", agentA)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Status != "verifying" || card.Pick == nil || e.Kind != "pass" || e.Text != "all green" ||
		card.PassedAt == nil || *card.PassedAt != e.At || card.MergeDueAt == nil || *card.MergeDueAt != e.At ||
		card.MergeChecks != 0 || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("card = %+v, event = %+v", card, e)
	}

	card, err = s.SetStatus(ctx, ka(3), "processing", "change request", agentA)
	if err != nil {
		t.Fatal(err)
	}
	if card.PassedAt != nil || card.MergeDueAt != nil || card.MergeChecks != 0 {
		t.Fatalf("change request kept pass: %+v", card)
	}
}

func TestBlockReleaseClose(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	for _, k := range []string{ka(3), ka(4), ka(5)} {
		giveAC(t, s, k)
		mustPick(t, s, k, agentA)
	}

	_, err := s.BlockCard(ctx, ka(3), " ", agentA)
	wantCode(t, err, Invalid)
	card, err := s.BlockCard(ctx, ka(3), "needs a decision", agentA)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Status != "blocked" || card.Pick != nil || e.Kind != "block" || e.From != "initial" || e.To != "blocked" || e.Text != "needs a decision" {
		t.Fatalf("block: card = %+v, event = %+v", card, e)
	}

	card, err = s.ReleaseCard(ctx, ka(4), "", agentA)
	if err != nil {
		t.Fatal(err)
	}
	if e := last(card); card.Pick != nil || card.Status != "initial" || e.Kind != "release" || e.Text != "Released" {
		t.Fatalf("release: card = %+v, event = %+v", card, e)
	}

	card, err = s.CloseCard(ctx, ka(5), "duplicate", agentA)
	if err != nil {
		t.Fatal(err)
	}
	if e := last(card); card.Status != "closed" || card.Pick != nil || e.Kind != "close" || e.Actor != agentA {
		t.Fatalf("close: card = %+v, event = %+v", card, e)
	}
}

func TestUnblockResetsCounters(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)
	setStatus(t, s, ka(3), "verifying")
	if _, err := s.PassCard(ctx, ka(3), "ok", agentA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FailVerify(ctx, ka(3), "flaky", agentA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE cards SET passed_at = 'x', merge_due_at = 'x', merge_checks = 2 WHERE key = ?", ka(3)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BlockCard(ctx, ka(3), "stuck", agentA); err != nil {
		t.Fatal(err)
	}
	card, err := s.Unblock(ctx, ka(3), "processing", "go on", human)
	if err != nil {
		t.Fatal(err)
	}
	if card.VerifyFailures != 0 || card.MergeChecks != 0 || card.MergeDueAt != nil || card.PassedAt != nil || card.Status != "processing" {
		t.Fatalf("card = %+v", card)
	}
}

func TestCreateTree(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	root := NewTree{Type: "story", Subject: "story", Children: []NewTree{
		{Type: "task", Subject: "t1", AC: []string{"a"}, Children: []NewTree{{Type: "bug", Subject: "b1"}}},
		{Type: "task", Subject: "t2"},
	}}
	node, err := s.CreateTree(ctx, repoA, new(ka(1)), root, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if node.Card.Key != ka(9) || *node.Card.Parent != ka(1) || len(node.Children) != 2 ||
		node.Children[0].Card.Key != ka(10) || node.Children[0].Card.AC[0] != "a" ||
		node.Children[0].Children[0].Card.Key != ka(11) || node.Children[1].Card.Key != ka(12) ||
		len(node.Children[1].Children) != 0 {
		t.Fatalf("node = %+v", node)
	}
	list, _ := s.ListCards(ctx, CardFilter{Repo: repoA})
	if got := keys(list[8:]); !slices.Equal(got, []string{ka(9), ka(10), ka(11), ka(12)}) {
		t.Fatalf("order = %v", got)
	}
	wantRanks(t, list)

	bad := NewTree{Type: "story", Subject: "ok", Children: []NewTree{{Type: "task", Subject: "ok"}, {Type: "nope", Subject: "x"}}}
	_, err = s.CreateTree(ctx, repoA, nil, bad, agentA)
	wantCode(t, err, Invalid)
	if after, _ := s.ListCards(ctx, CardFilter{Repo: repoA}); len(after) != 12 {
		t.Fatalf("failed tree left %d cards", len(after))
	}
	_, err = s.CreateTree(ctx, repoA, new(kb(1)), NewTree{Type: "task", Subject: "x"}, agentA)
	wantCode(t, err, CrossRepo)
}

func TestBadFieldBeatsBadParent(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(6), "closed")
	for _, parent := range []string{"CO-" + repoA + "-99", kb(1), ka(6)} {
		_, err := s.CreateCard(ctx, NewCard{Repo: repoA, Type: "nope", Subject: "x", Parent: new(parent)}, human)
		wantCode(t, err, Invalid)
		tree := NewTree{Type: "story", Subject: "ok", Children: []NewTree{{Type: "task", Subject: " "}}}
		_, err = s.CreateTree(ctx, repoA, new(parent), tree, agentA)
		wantCode(t, err, Invalid)
	}
	_, err := s.CreateCard(ctx, NewCard{Repo: "00000000", Type: "task", Subject: "x", Place: "middle"}, human)
	if err == nil || !strings.Contains(err.Error(), "unknown repository") {
		t.Fatalf("err = %v, want unknown repository", err)
	}
}

func TestCreateTreeLimits(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	chain := func(depth int) NewTree {
		n := NewTree{Type: "task", Subject: "leaf"}
		for range depth - 1 {
			n = NewTree{Type: "story", Subject: "level", Children: []NewTree{n}}
		}
		return n
	}
	wide := func(nodes int) NewTree {
		root := NewTree{Type: "story", Subject: "root"}
		for range nodes - 1 {
			root.Children = append(root.Children, NewTree{Type: "task", Subject: "t"})
		}
		return root
	}

	if _, err := s.CreateTree(ctx, repoA, nil, chain(MaxTreeDepth), agentA); err != nil {
		t.Fatalf("depth %d: %v", MaxTreeDepth, err)
	}
	_, err := s.CreateTree(ctx, repoA, nil, chain(MaxTreeDepth+1), agentA)
	wantCode(t, err, Invalid)

	if _, err := s.CreateTree(ctx, repoA, nil, wide(MaxTreeNodes), agentA); err != nil {
		t.Fatalf("%d nodes: %v", MaxTreeNodes, err)
	}
	_, err = s.CreateTree(ctx, repoA, nil, wide(MaxTreeNodes+1), agentA)
	wantCode(t, err, Invalid)

	list, _ := s.ListCards(ctx, CardFilter{Repo: repoA})
	if want := 8 + MaxTreeDepth + MaxTreeNodes; len(list) != want {
		t.Fatalf("cards = %d, want %d", len(list), want)
	}
	wantRanks(t, list)
}

func TestSyncRules(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	r, err := s.GetRules(ctx, repoA)
	if err != nil || !reflect.DeepEqual(r, DefaultRules()) {
		t.Fatalf("rules before sync = %+v, %v", r, err)
	}
	_, err = s.GetRules(ctx, "00000000")
	wantCode(t, err, Invalid)

	text := "version: 1\nrepo:\n  hash: " + strings.ToLower(repoA) + "\n  name: renamed\nverify:\n  - make test\nhandle_time: 1h\n"
	repo, r, err := s.SyncRules(ctx, []byte(text), agentA)
	if err != nil {
		t.Fatal(err)
	}
	if repo.Hash != repoA || repo.Name != "renamed" || r.HandleTime != 60 || !slices.Equal(r.Verify, []string{"make test"}) {
		t.Fatalf("repo = %+v, rules = %+v", repo, r)
	}
	if got, _ := s.GetRules(ctx, repoA); !reflect.DeepEqual(got, r) {
		t.Fatalf("GetRules = %+v, want %+v", got, r)
	}
	if got, _ := s.GetRules(ctx, repoB); !reflect.DeepEqual(got, DefaultRules()) {
		t.Fatalf("other repo rules = %+v", got)
	}
	repo, _, err = s.SyncRules(ctx, []byte(text), agentB)
	if err != nil || repo.Name != "renamed" {
		t.Fatalf("resync = %+v, %v", repo, err)
	}

	rows, err := s.db.Query("SELECT actor_kind, actor_name, old_rules, new_rules FROM repo_rules_log WHERE repo = ? ORDER BY seq", repoA)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var log []string
	for rows.Next() {
		var kind, name, newRules string
		var old sql.NullString
		if err := rows.Scan(&kind, &name, &old, &newRules); err != nil {
			t.Fatal(err)
		}
		log = append(log, fmt.Sprintf("%s/%s old=%v new=%v", kind, name, old.Valid, newRules != ""))
	}
	if want := []string{"agent/claude old=false new=true", "agent/codex old=true new=true"}; !slices.Equal(log, want) {
		t.Fatalf("log = %v", log)
	}
	var by string
	if err := s.db.QueryRow("SELECT synced_by FROM repo_rules WHERE repo = ?", repoA).Scan(&by); err != nil || by != "codex" {
		t.Fatalf("synced_by = %s, %v", by, err)
	}

	for _, bad := range []string{
		"version: 1\nrepo:\n  hash: 00000000\n",
		"version: 1\nrepo:\n  hash: " + repoA + "\nhandle_time: 1m\n",
	} {
		_, _, err = s.SyncRules(ctx, []byte(bad), agentA)
		wantCode(t, err, Invalid)
	}
	_, _, err = s.SyncRules(ctx, []byte(text), human)
	wantCode(t, err, Invalid)
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM repo_rules_log").Scan(&n); err != nil || n != 2 {
		t.Fatalf("log rows = %d, %v", n, err)
	}
}

func TestLegacyRulesReadAsPrivate(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	legacy := `{"defaultBranch":"trunk","trailer":"Cardout","verify":[],"maxRetries":3,"onMissingAc":true,"handleTimeMinutes":30,"mergeIntervalMinutes":15,"mergeLimit":5}`
	if _, err := s.db.Exec("INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES (?, ?, '2026-01-01T00:00:00Z', 'claude')", repoA, legacy); err != nil {
		t.Fatal(err)
	}
	r, err := s.GetRules(ctx, repoA)
	if err != nil || r.Visibility != "private" || r.DefaultBranch != "trunk" {
		t.Fatalf("rules = %+v, %v", r, err)
	}
	if _, r, err = s.SyncRules(ctx, []byte("version: 1\nrepo:\n  hash: "+repoA+"\nseo:\n  visibility: public\n"), agentA); err != nil || r.Visibility != "public" {
		t.Fatalf("sync = %+v, %v", r, err)
	}
	if r, err = s.GetRules(ctx, repoA); err != nil || r.Visibility != "public" {
		t.Fatalf("rules after sync = %+v, %v", r, err)
	}
}

// passed picks key, moves it to verifying and passes it.
func passed(t *testing.T, s *SQLite, key string) Card {
	t.Helper()
	giveAC(t, s, key)
	mustPick(t, s, key, agentA)
	setStatus(t, s, key, "verifying")
	c, err := s.PassCard(context.Background(), key, "ok", agentA)
	if err != nil {
		t.Fatalf("PassCard %s: %v", key, err)
	}
	return c
}

func TestMergeDue(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	passed(t, s, ka(3))
	passed(t, s, ka(4))
	passed(t, s, ka(5))
	setStatus(t, s, ka(4), "closed")
	setStatus(t, s, ka(5), "blocked")
	setStatus(t, s, ka(7), "planning")
	setStatus(t, s, ka(8), "merged")
	if _, err := s.db.Exec("UPDATE cards SET merge_due_at = '2099-01-01T00:00:00.000Z' WHERE key = ?", ka(7)); err != nil {
		t.Fatal(err)
	}

	due, open, err := s.MergeDue(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys(due), []string{ka(3)}) || !slices.Equal(open, []string{ka(3), ka(7)}) {
		t.Fatalf("due = %v, open = %v", keys(due), open)
	}
	if _, err := s.MergeReport(ctx, repoA, nil, []string{ka(3)}, agentA); err != nil {
		t.Fatal(err)
	}
	if due, _, _ := s.MergeDue(ctx, repoA); len(due) != 0 {
		t.Fatalf("due before interval = %v", keys(due))
	}
	clock.advance(15 * time.Minute)
	if due, _, _ := s.MergeDue(ctx, repoA); !slices.Equal(keys(due), []string{ka(3)}) {
		t.Fatalf("due after interval = %v", keys(due))
	}
	_, _, err = s.MergeDue(ctx, "00000000")
	wantCode(t, err, Invalid)
}

func TestMergeReport(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nmerge_check:\n  interval: 10m\n  limit: 2\n")
	passed(t, s, ka(3))
	passed(t, s, ka(4))
	setStatus(t, s, ka(7), "planning")
	setStatus(t, s, ka(8), "closed")

	res, err := s.MergeReport(ctx, repoA, []string{ka(3), ka(7), ka(8), ka(2), kb(1), ka(99)}, []string{ka(3), ka(4), ka(5)}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	want := MergeResult{
		Merged:  []string{ka(3), ka(7)},
		Counted: []string{ka(4)},
		Blocked: []string{},
		Skipped: []string{ka(8), ka(2), kb(1), ka(99), ka(5)},
	}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("res = %+v", res)
	}
	c3, _ := s.GetCard(ctx, ka(3))
	if c3.Status != "merged" || c3.Pick != nil || last(c3).Kind != "merge" || last(c3).From != "verifying" {
		t.Fatalf("c3 = %+v", c3)
	}
	c4, _ := s.GetCard(ctx, ka(4))
	if e := last(c4); c4.Status != "verifying" || c4.MergeChecks != 1 || c4.MergeDueAt == nil ||
		*c4.MergeDueAt != plusMinutes(t, e.At, 10) || e.Kind != "merge" || c4.Pick == nil {
		t.Fatalf("c4 = %+v", c4)
	}

	res, _ = s.MergeReport(ctx, repoA, nil, []string{ka(4)}, agentA)
	if !slices.Equal(res.Skipped, []string{ka(4)}) {
		t.Fatalf("not due = %+v", res)
	}
	clock.advance(10 * time.Minute)
	res, _ = s.MergeReport(ctx, repoA, nil, []string{ka(4)}, agentA)
	if !slices.Equal(res.Blocked, []string{ka(4)}) {
		t.Fatalf("limit = %+v", res)
	}
	c4, _ = s.GetCard(ctx, ka(4))
	if c4.Status != "blocked" || c4.Pick != nil || c4.MergeChecks != 2 {
		t.Fatalf("c4 = %+v", c4)
	}
	c4, err = s.Unblock(ctx, ka(4), "verifying", "retry", human)
	if err != nil || c4.MergeChecks != 0 || c4.MergeDueAt != nil || c4.PassedAt != nil {
		t.Fatalf("unblocked = %+v, %v", c4, err)
	}

	_, err = s.MergeReport(ctx, repoA, nil, nil, human)
	wantCode(t, err, Invalid)
	_, err = s.MergeReport(ctx, "00000000", nil, nil, agentA)
	wantCode(t, err, Invalid)
}

func TestDerivedStatus(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	status := func(key string) (string, bool) {
		t.Helper()
		c, err := s.GetCard(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		return c.Status, c.Derived
	}
	if st, d := status(ka(1)); st != "initial" || !d {
		t.Fatalf("fresh epic = %s, %v", st, d)
	}
	if st, d := status(ka(3)); st != "initial" || d {
		t.Fatalf("task = %s, %v", st, d)
	}

	setStatus(t, s, ka(4), "planning")
	if st, _ := status(ka(2)); st != "processing" {
		t.Fatalf("story with a started child = %s", st)
	}
	if st, _ := status(ka(1)); st != "processing" {
		t.Fatalf("epic with a started grandchild = %s", st)
	}

	for _, k := range []string{ka(3), ka(4), ka(5)} {
		setStatus(t, s, k, "closed")
	}
	if st, _ := status(ka(2)); st != "closed" {
		t.Fatalf("story of closed children = %s", st)
	}
	setStatus(t, s, ka(4), "merged")
	setStatus(t, s, ka(7), "merged")
	setStatus(t, s, ka(8), "closed")
	if st, _ := status(ka(1)); st != "merged" {
		t.Fatalf("epic of done children = %s", st)
	}
	setStatus(t, s, ka(1), "blocked")
	if st, _ := status(ka(1)); st != "merged" {
		t.Fatalf("stored non-closed status leaked: %s", st)
	}

	setStatus(t, s, ka(6), "closed")
	setStatus(t, s, ka(7), "processing")
	setStatus(t, s, ka(8), "processing")
	if st, d := status(ka(6)); st != "closed" || d {
		t.Fatalf("stored closed story = %s, %v", st, d)
	}

	tree, _ := s.Tree(ctx, ka(1))
	anc, _ := s.Ancestors(ctx, ka(3))
	list, _ := s.ListCards(ctx, CardFilter{Repo: repoA, Type: []string{"epic"}})
	if tree.Card.Status != "processing" || anc[0].Status != "processing" || anc[1].Status != "merged" ||
		list[0].Status != "processing" || !list[0].Derived {
		t.Fatalf("tree = %s, ancestors = %+v, list = %+v", tree.Card.Status, anc, list)
	}
	counts, _ := s.Counts(ctx, repoA)
	if counts["processing"] != 3 || counts["blocked"] != 0 || counts["merged"] != 2 || counts["closed"] != 3 {
		t.Fatalf("counts = %v", counts)
	}

	for _, k := range []string{ka(1), ka(2)} {
		_, err := s.PickCard(ctx, k, agentA)
		wantCode(t, err, Forbidden)
	}
}

func TestClosedParent(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(6), "closed")
	setStatus(t, s, ka(8), "closed")

	_, err := s.CreateCard(ctx, NewCard{Repo: repoA, Type: "task", Subject: "x", Parent: new(ka(6))}, human)
	wantCode(t, err, Forbidden)
	_, err = s.CreateCard(ctx, NewCard{Repo: repoA, Type: "bug", Subject: "x", Parent: new(ka(8))}, human)
	wantCode(t, err, Forbidden)
	_, err = s.CreateTree(ctx, repoA, new(ka(6)), NewTree{Type: "task", Subject: "x"}, agentA)
	wantCode(t, err, Forbidden)
	_, err = s.UpdateCard(ctx, ka(3), CardPatch{SetParent: true, Parent: new(ka(6))}, human)
	wantCode(t, err, Forbidden)

	for _, k := range []string{ka(3), ka(4), ka(5)} {
		setStatus(t, s, k, "closed")
	}
	if _, err := s.CreateCard(ctx, NewCard{Repo: repoA, Type: "task", Subject: "x", Parent: new(ka(2))}, human); err != nil {
		t.Fatalf("derived closed parent: %v", err)
	}
	if _, err := s.UpdateCard(ctx, ka(7), CardPatch{SetParent: true, Parent: new(ka(2))}, human); err != nil {
		t.Fatalf("re-parent under derived closed: %v", err)
	}
}

func TestPublicRepos(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	extra := []NewRepo{{Hash: "C0FFEE00", Name: "cmj/aaa"}, {Hash: "D00DFEED", Name: "cmj/never-synced"}, {Hash: "E0E0E0E0", Name: "cmj/private"}}
	for _, r := range extra {
		if _, err := s.CreateRepo(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	legacy := `{"defaultBranch":"trunk","trailer":"Cardout","verify":[],"maxRetries":3,"onMissingAc":true,"handleTimeMinutes":30,"mergeIntervalMinutes":15,"mergeLimit":5}`
	if _, err := s.db.Exec("INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES (?, ?, '2026-01-01T00:00:00Z', 'claude')", repoA, legacy); err != nil {
		t.Fatal(err)
	}
	for hash, v := range map[string]string{repoB: "public", "C0FFEE00": "public", "E0E0E0E0": "private"} {
		if _, _, err := s.SyncRules(ctx, []byte("version: 1\nrepo:\n  hash: "+hash+"\nseo:\n  visibility: "+v+"\n"), agentA); err != nil {
			t.Fatal(err)
		}
	}

	repos, err := s.PublicRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range repos {
		got = append(got, r.Hash+" "+r.Name)
	}
	if want := []string{"C0FFEE00 cmj/aaa", repoB + " cmj/wisdom"}; !slices.Equal(got, want) {
		t.Errorf("PublicRepos = %v, want %v", got, want)
	}

	if r, err := s.PublicRepo(ctx, repoB); err != nil || r.Name != "cmj/wisdom" {
		t.Errorf("PublicRepo(public) = %+v, %v", r, err)
	}
	for _, hash := range []string{repoA, "D00DFEED", "E0E0E0E0", "FFFFFFFF"} {
		_, err := s.PublicRepo(ctx, hash)
		wantCode(t, err, NotFound)
	}

	empty := open(t)
	if repos, err := empty.PublicRepos(ctx); err != nil || repos == nil || len(repos) != 0 {
		t.Errorf("empty PublicRepos = %#v, %v, want empty non-nil", repos, err)
	}
}
