package sqlstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store/migrations"
)

const (
	repoA = "3F9A1B2C"
	repoB = "A7C04E91"
)

var human = core.Actor{Kind: "human", Name: "local"}

// hashRand yields the bytes of hashes in order, so CreateRepo generates them, then random bytes.
func hashRand(hashes ...string) io.Reader {
	var b []byte
	for _, h := range hashes {
		d, err := hex.DecodeString(h)
		if err != nil {
			panic(err)
		}
		b = append(b, d...)
	}
	return io.MultiReader(bytes.NewReader(b), rand.Reader)
}

func testURL(hash string) string { return "https://example.invalid/test/" + strings.ToLower(hash) }

// addRepo creates a repo with a fixed hash and a URL under example.invalid.
func addRepo(t *testing.T, s *SQL, hash, name string) core.Repo {
	t.Helper()
	s.rand = hashRand(hash)
	r, err := s.CreateRepo(context.Background(), core.NewRepo{URL: testURL(hash), Name: name})
	if err != nil || r.Hash != hash {
		t.Fatalf("CreateRepo %s = %+v, %v", hash, r, err)
	}
	return r
}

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

func open(t *testing.T) *SQL {
	s, _ := openClock(t)
	return s
}

func openClock(t *testing.T) (*SQL, *testClock) {
	t.Helper()
	clock := &testClock{tick: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	return openStore(t, WithClock(clock.now)), clock
}

// fixture builds repo A:
//
//	1 epic
//	├─ 2 story ─ 3 task, 4 task, 5 bug
//	├─ 6 story ─ 7 task
//	└─ 8 task
//
// plus repo B with card 1, in rank order A1..A8. Task 8 sits beneath the epic as a card filed
// before the hierarchy rule did: it is filed top-level and moved there in SQL.
func fixture(t *testing.T) *SQL {
	t.Helper()
	s, _ := fixtureClock(t)
	return s
}

func fixtureClock(t *testing.T) (*SQL, *testClock) {
	t.Helper()
	s, clock := openClock(t)
	addRepo(t, s, repoA, "cmj/cardout")
	addRepo(t, s, repoB, "cmj/wisdom")
	cards := []core.NewCard{
		{Type: "epic", Subject: "epic"},
		{Type: "story", Subject: "story 2", Parent: new(ka(1))},
		{Type: "task", Subject: "task 3", Parent: new(ka(2))},
		{Type: "task", Subject: "task 4", Parent: new(ka(2))},
		{Type: "bug", Subject: "bug 5", Parent: new(ka(2))},
		{Type: "story", Subject: "story 6", Parent: new(ka(1))},
		{Type: "task", Subject: "task 7", Parent: new(ka(6))},
		{Type: "task", Subject: "task 8"},
	}
	for _, c := range cards {
		c.Repo = repoA
		mustCreate(t, s, c)
	}
	legacyParent(t, s, ka(8), ka(1))
	mustCreate(t, s, core.NewCard{Repo: repoB, Type: "task", Subject: "b1"})
	return s, clock
}

// legacyParent puts key beneath parent in SQL, bypassing the hierarchy rule, as a card filed
// before the rule was enforced.
func legacyParent(t *testing.T, s *SQL, key, parent string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE cards SET parent = ? WHERE key = ?"), parent, key); err != nil {
		t.Fatalf("legacyParent: %v", err)
	}
}

func mustCreate(t *testing.T, s *SQL, in core.NewCard) core.Card {
	t.Helper()
	c, err := s.CreateCard(context.Background(), in, human)
	if err != nil {
		t.Fatalf("CreateCard %+v: %v", in, err)
	}
	return c
}

func setStatus(t *testing.T, s *SQL, key, status string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE cards SET status = ? WHERE key = ?"), status, key); err != nil {
		t.Fatalf("setStatus: %v", err)
	}
}

func setPick(t *testing.T, s *SQL, key string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE cards SET pick_at = 'x', pick_agent = 'claude', lease_at = '2026-12-01T00:00:00.000Z' WHERE key = ?"), key); err != nil {
		t.Fatalf("setPick: %v", err)
	}
}

func keys(cards []core.Card) []string {
	out := make([]string, len(cards))
	for i, c := range cards {
		out[i] = c.Key
	}
	return out
}

func wantCode(t *testing.T, err error, code core.Code) {
	t.Helper()
	if got := core.CodeOf(err); got != code {
		t.Fatalf("code = %q (err %v), want %q", got, err, code)
	}
}

func wantRanks(t *testing.T, cards []core.Card) {
	t.Helper()
	for i, c := range cards {
		if c.Rank != i {
			t.Fatalf("rank of %s = %d, want %d", c.Key, c.Rank, i)
		}
	}
}

func last(c core.Card) core.Event { return c.Activity[len(c.Activity)-1] }

// full re-reads c, a card of a list or tree, with its activity.
func full(t *testing.T, s *SQL, c core.Card) core.Card {
	t.Helper()
	got, err := s.GetCard(context.Background(), c.Key)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCreateRepo(t *testing.T) {
	s := open(t)
	ctx := context.Background()

	gen, err := s.CreateRepo(ctx, core.NewRepo{URL: "git@github.com:CMJ0121/CardOut.git", Name: "  zeta  "})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9A-F]{8}$`).MatchString(gen.Hash) || gen.Name != "zeta" || gen.NextID != 1 ||
		gen.URL == nil || *gen.URL != "https://github.com/cmj0121/cardout" || gen.HasToken || gen.ReadStatus != core.ReadUnknown {
		t.Fatalf("generated repo = %+v", gen)
	}
	s.rand = hashRand(repoB)
	named, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://gitlab.com/group/sub/proj.git"})
	if err != nil || named.Hash != repoB || named.Name != "sub/proj" {
		t.Fatalf("default name repo = %+v, %v", named, err)
	}
	addRepo(t, s, repoA, "alpha")

	for _, dup := range []string{"https://github.com/cmj0121/CARDOUT.GIT", "git@github.com:cmj0121/cardout.Git"} {
		_, err = s.CreateRepo(ctx, core.NewRepo{URL: dup})
		wantCode(t, err, core.Conflict)
	}
	_, err = s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj0121/CARDOUT/"})
	wantCode(t, err, core.Conflict)
	if want := "repository https://github.com/cmj0121/cardout already exists as " + gen.Hash; err.Error() != want {
		t.Fatalf("conflict = %q, want %q", err, want)
	}
	for _, in := range []core.NewRepo{{}, {URL: "/tmp/repo"}, {URL: "file:///tmp/repo"}, {URL: "https://github.com/only"}} {
		_, err = s.CreateRepo(ctx, in)
		wantCode(t, err, core.Invalid)
	}

	repos, err := s.ListRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range repos {
		got = append(got, r.Hash+" "+r.Name)
	}
	if want := []string{repoA + " alpha", repoB + " sub/proj", gen.Hash + " zeta"}; !slices.Equal(got, want) {
		t.Fatalf("ListRepos = %v, want %v", got, want)
	}
}

func TestCreateRepoRetriesHashCollision(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	addRepo(t, s, repoA, "a")
	s.rand = hashRand(repoA, repoA, repoB)
	r, err := s.CreateRepo(ctx, core.NewRepo{URL: testURL(repoB)})
	if err != nil || r.Hash != repoB {
		t.Fatalf("CreateRepo = %+v, %v; want %s after two collisions", r, err, repoB)
	}
	s.rand = hashRand(repoA, repoA, repoA, repoA, repoA, repoB)
	if _, err := s.CreateRepo(ctx, core.NewRepo{URL: testURL("0000000C")}); err == nil {
		t.Fatal("five collisions did not fail")
	}
	if repos, _ := s.ListRepos(ctx); len(repos) != 2 {
		t.Fatalf("repos = %+v", repos)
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

	bottom := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "  Add CSV button  "})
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

	top := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "bug", Subject: "Top bug", Place: "top", Summary: "s", AC: []string{"a"}})
	if top.Key != ka(10) || top.Summary != "s" || !slices.Equal(top.AC, []string{"a"}) {
		t.Fatalf("top = %+v", top)
	}
	if other := mustCreate(t, s, core.NewCard{Repo: repoB, Type: "task", Subject: "B"}); other.Key != kb(2) {
		t.Fatalf("other key = %s", other.Key)
	}

	list, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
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
		in   core.NewCard
		code core.Code
	}{
		{core.NewCard{Repo: repoA, Type: "task", Subject: "  "}, core.Invalid},
		{core.NewCard{Repo: repoA, Type: "chore", Subject: "x"}, core.Invalid},
		{core.NewCard{Repo: repoA, Type: "task", Subject: "x", Place: "middle"}, core.Invalid},
		{core.NewCard{Repo: "00000000", Type: "task", Subject: "x"}, core.Invalid},
		{core.NewCard{Repo: repoA, Type: "task", Subject: "x", Parent: new(ka(99))}, core.NotFound},
		{core.NewCard{Repo: repoA, Type: "task", Subject: "x", Parent: new(kb(1))}, core.CrossRepo},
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
			c, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: fmt.Sprintf("p%d", i)}, human)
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
	list, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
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
	beforeB, _ := s.ListCards(ctx, core.CardFilter{Repo: repoB})

	list, err := s.MoveCard(ctx, ka(7), core.Target{Before: ka(3)}, human)
	if err != nil {
		t.Fatal(err)
	}
	order := keys(list)
	if slices.Index(order, ka(7))+1 != slices.Index(order, ka(3)) {
		t.Fatalf("order = %v", order)
	}
	wantRanks(t, list)
	again, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if !slices.Equal(keys(again), order) {
		t.Fatalf("listed %v, moved %v", keys(again), order)
	}
	moved, _ := s.GetCard(ctx, ka(7))
	if e := last(moved); e.Kind != "reorder" || e.Text != "Moved before "+ka(3) || moved.UpdatedAt != e.At {
		t.Fatalf("event = %+v", e)
	}

	list, err = s.MoveCard(ctx, ka(1), core.Target{After: ka(8)}, human)
	if err != nil {
		t.Fatal(err)
	}
	if list[len(list)-1].Key != ka(1) || last(full(t, s, list[len(list)-1])).Text != "Moved after "+ka(8) {
		t.Fatalf("order = %v", keys(list))
	}
	afterB, _ := s.ListCards(ctx, core.CardFilter{Repo: repoB})
	if !slices.Equal(keys(afterB), keys(beforeB)) || afterB[0].Rank != 0 {
		t.Fatalf("repo B changed: %v", keys(afterB))
	}
}

func TestMoveCardRejectsBadTargets(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	cases := []struct {
		key  string
		to   core.Target
		code core.Code
	}{
		{ka(1), core.Target{Before: kb(1)}, core.CrossRepo},
		{ka(1), core.Target{}, core.Invalid},
		{ka(1), core.Target{Before: ka(2), After: ka(3)}, core.Invalid},
		{ka(1), core.Target{Before: ka(1)}, core.Invalid},
		{ka(1), core.Target{Before: ka(99)}, core.NotFound},
		{ka(99), core.Target{Before: ka(1)}, core.NotFound},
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

	merged, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Status: []string{"merged"}})
	if err != nil || !slices.Equal(keys(merged), []string{ka(6), ka(7)}) {
		t.Fatalf("merged = %v, %v", keys(merged), err)
	}
	mixed, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA, Status: []string{"blocked", "queued"}, Type: []string{"bug", "epic"}})
	if !slices.Equal(keys(mixed), []string{ka(1), ka(5)}) {
		t.Fatalf("mixed = %v", keys(mixed))
	}
	none, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA, Status: []string{"closed"}})
	if none == nil || len(none) != 0 {
		t.Fatalf("none = %#v", none)
	}

	_, err = s.ListCards(ctx, core.CardFilter{})
	wantCode(t, err, core.Invalid)
	_, err = s.ListCards(ctx, core.CardFilter{Repo: repoA, Status: []string{"bogus"}})
	wantCode(t, err, core.Invalid)
	_, err = s.ListCards(ctx, core.CardFilter{Repo: repoA, Type: []string{"chore"}})
	wantCode(t, err, core.Invalid)

	counts, err := s.Counts(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, st := range core.Statuses {
		n, ok := counts[st]
		if !ok {
			t.Fatalf("status %s missing", st)
		}
		total += n
	}
	if len(counts) != len(core.Statuses) || counts["merged"] != 2 || counts["blocked"] != 1 || total != 8 {
		t.Fatalf("counts = %v", counts)
	}
	_, err = s.Counts(ctx, "00000000")
	wantCode(t, err, core.Invalid)
}

func TestListCardsQuery(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if _, err := s.UpdateCard(ctx, ka(8), core.CardPatch{Summary: new("Fix the Login FLOW")}, agentA); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string][]string{
		"":           keys(all),
		"  ":         keys(all),
		"STORY":      {ka(2), ka(6)},
		" task 7 ":   {ka(7)},
		"login flow": {ka(8)},
		"nothing":    {},
	} {
		got, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Query: q})
		if err != nil || got == nil || !slices.Equal(keys(got), want) {
			t.Errorf("query %q = %v, %v; want %v", q, keys(got), err, want)
		}
	}
	got, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Query: "task", Type: []string{"bug"}})
	if err != nil || len(got) != 0 {
		t.Errorf("query with type = %v, %v", keys(got), err)
	}
	if _, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Query: strings.Repeat("q", 200)}); err != nil {
		t.Errorf("200-char query: %v", err)
	}
	_, err = s.ListCards(ctx, core.CardFilter{Repo: repoA, Query: strings.Repeat("q", 201)})
	wantCode(t, err, core.Invalid)
}

func TestTreeAndAncestors(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	childKeys := func(n core.Node) []string {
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
	if _, err := s.MoveCard(ctx, ka(5), core.Target{Before: ka(3)}, human); err != nil {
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
	wantCode(t, err, core.NotFound)
	_, err = s.Tree(ctx, ka(99))
	wantCode(t, err, core.NotFound)
	_, err = s.Ancestors(ctx, ka(99))
	wantCode(t, err, core.NotFound)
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
	e := last(card.Card)
	if card.Status != "closed" || card.Pick != nil || card.UpdatedAt != e.At || card.StackedBlocked == nil || len(card.StackedBlocked) != 0 {
		t.Fatalf("card = %+v", card)
	}
	if e.Kind != "close" || e.From != "verifying" || e.To != "closed" || e.Text != "Superseded by PR #20" {
		t.Fatalf("event = %+v", e)
	}

	_, err = s.CloseCard(ctx, ka(3), "no", human)
	wantCode(t, err, core.Forbidden)
	_, err = s.CloseCard(ctx, ka(4), " ", human)
	wantCode(t, err, core.Invalid)
	_, err = s.CloseCard(ctx, ka(99), "x", human)
	wantCode(t, err, core.NotFound)
}

func TestCloseMergedCardHumanOnly(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	stack(t, s, ka(8), ka(7), human)
	setStatus(t, s, ka(7), "merged")
	for _, by := range []core.Actor{agentA, core.System} {
		_, err := s.CloseCard(ctx, ka(7), "tidy", by)
		wantCode(t, err, core.Forbidden)
	}
	card, err := s.CloseCard(ctx, ka(7), "tidy", human)
	if err != nil {
		t.Fatal(err)
	}
	if e := last(card.Card); card.Status != "closed" || e.Kind != "close" || e.From != "merged" || e.Actor != human {
		t.Fatalf("card = %+v", card)
	}
	if card.StackedBlocked == nil || len(card.StackedBlocked) != 0 {
		t.Fatalf("closing a merged card blocked %v", card.StackedBlocked)
	}
	if c, _ := s.GetCard(ctx, ka(8)); c.Status == "blocked" {
		t.Fatalf("closing a merged base blocked its stack")
	}
	_, err = s.CloseCard(ctx, ka(7), "again", human)
	wantCode(t, err, core.Forbidden)
}

func TestCloseMerged(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	passed(t, s, ka(3))
	res, err := s.MergeCheck(ctx, repoA, core.MergeScan{Landed: []core.Landing{{Key: ka(3)}}, Checked: []string{ka(3)}}, core.System)
	if err != nil || !slices.Equal(res.Merged, []string{ka(3)}) {
		t.Fatalf("agent-merged PR not marked merged: %+v, %v", res, err)
	}
	setStatus(t, s, ka(4), "merged")
	setStatus(t, s, ka(5), "closed")
	setStatus(t, s, ka(7), "verifying")
	setStatus(t, s, ka(8), "merged")
	setStatus(t, s, kb(1), "merged")

	for _, by := range []core.Actor{agentA, core.System} {
		_, err := s.CloseMerged(ctx, repoA, "tidy", by)
		wantCode(t, err, core.Forbidden)
	}
	if c, _ := s.GetCard(ctx, ka(3)); c.Status != "merged" {
		t.Fatalf("refused bulk close changed %s: %s", ka(3), c.Status)
	}
	_, err = s.CloseMerged(ctx, repoA, " ", human)
	wantCode(t, err, core.Invalid)
	_, err = s.CloseMerged(ctx, "00000000", "tidy", human)
	wantCode(t, err, core.Invalid)

	closed, err := s.CloseMerged(ctx, repoA, "  tidy up ", human)
	if err != nil {
		t.Fatal(err)
	}
	// Story 2 of 3, 4 (merged) and 5 (closed) is verifying its goal, not merged.
	if !slices.Equal(keys(closed), []string{ka(3), ka(4), ka(8)}) {
		t.Fatalf("closed = %v", keys(closed))
	}
	for _, k := range keys(closed) {
		c, _ := s.GetCard(ctx, k)
		e := last(c)
		if c.Status != "closed" || e.Kind != "close" || e.From != "merged" || e.To != "closed" || e.Text != "tidy up" || e.Actor != human {
			t.Fatalf("%s = %s, last %+v", k, c.Status, e)
		}
	}
	c3, _ := s.GetCard(ctx, ka(3))
	if !slices.ContainsFunc(c3.Activity, func(e core.Event) bool { return e.Kind == "merge" && e.To == "merged" }) {
		t.Fatalf("merge event lost: %+v", c3.Activity)
	}
	if c, _ := s.GetCard(ctx, ka(7)); c.Status != "verifying" {
		t.Fatalf("%s = %s", ka(7), c.Status)
	}
	if c, _ := s.GetCard(ctx, kb(1)); c.Status != "merged" {
		t.Fatalf("other repo's card = %s", c.Status)
	}
	if again, err := s.CloseMerged(ctx, repoA, "tidy", human); err != nil || again == nil || len(again) != 0 {
		t.Fatalf("second bulk close = %v, %v", again, err)
	}
}

func TestUnblock(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(5), "blocked")
	setPick(t, s, ka(5))

	for _, to := range []string{"merged", "blocked", "bogus"} {
		_, err := s.Unblock(ctx, ka(5), to, "x", human)
		wantCode(t, err, core.Invalid)
	}
	_, err := s.Unblock(ctx, ka(5), "planning", "", human)
	wantCode(t, err, core.Invalid)
	_, err = s.Unblock(ctx, ka(4), "planning", "x", human)
	wantCode(t, err, core.Forbidden)
	_, err = s.Unblock(ctx, ka(99), "planning", "x", human)
	wantCode(t, err, core.NotFound)

	setStatus(t, s, ka(4), "blocked")
	if c, err := s.Unblock(ctx, ka(4), "queued", "ready again", human); err != nil || c.Status != "queued" {
		t.Fatalf("unblock to queued = %+v, %v", c, err)
	}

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
	wantCode(t, err, core.Invalid)
	_, err = s.Comment(ctx, ka(99), "x", human)
	wantCode(t, err, core.NotFound)
}

func TestUpdateCardEdits(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	before, _ := s.GetCard(ctx, ka(4))

	card, err := s.UpdateCard(ctx, ka(4), core.CardPatch{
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

	same, err := s.UpdateCard(ctx, ka(4), core.CardPatch{Subject: new("New subject"), Type: new("bug"), SetParent: true, Parent: new(ka(6))}, human)
	if err != nil || len(same.Activity) != len(card.Activity) || same.UpdatedAt != card.UpdatedAt {
		t.Fatalf("no-op patch = %+v, %v", same, err)
	}

	cleared, err := s.UpdateCard(ctx, ka(4), core.CardPatch{SetParent: true, AC: new([]string(nil))}, human)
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
		p    core.CardPatch
		code core.Code
	}{
		{ka(99), core.CardPatch{}, core.NotFound},
		{ka(7), core.CardPatch{Summary: new("x")}, core.Forbidden},
		{ka(8), core.CardPatch{Summary: new("x")}, core.Forbidden},
		{ka(3), core.CardPatch{Subject: new("  ")}, core.Invalid},
		{ka(3), core.CardPatch{Type: new("chore")}, core.Invalid},
		{ka(3), core.CardPatch{SetParent: true, Parent: new(ka(99))}, core.NotFound},
		{ka(3), core.CardPatch{SetParent: true, Parent: new(kb(1))}, core.CrossRepo},
		{ka(3), core.CardPatch{SetParent: true, Parent: new(ka(3))}, core.Invalid},
		{ka(1), core.CardPatch{SetParent: true, Parent: new(ka(3))}, core.Invalid},
		{ka(2), core.CardPatch{SetParent: true, Parent: new(ka(5))}, core.Invalid},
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
	card, err := s.UpdateCard(ctx, ka(1), core.CardPatch{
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

	same, err := s.UpdateCard(ctx, ka(1), core.CardPatch{SetBranch: true, Branch: new("feat/board-1.2")}, human)
	if err != nil || len(same.Activity) != len(card.Activity) {
		t.Fatalf("no-op patch = %+v, %v", same, err)
	}

	cleared, err := s.UpdateCard(ctx, ka(1), core.CardPatch{SetBranch: true, SetPR: true}, human)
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
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	badBranches := []string{"", "  ", "-feat", "feat..x", "feat x", "feat~1", "fe@t", strings.Repeat("b", core.MaxBranch+1)}
	badPRs := []string{"", "github.com/x/y/pull/1", "ftp://github.com/x", "https://", "javascript:alert(1)", "http://%zz",
		"https://github.com/" + strings.Repeat("p", core.MaxPR)}
	for _, b := range badBranches {
		_, err := s.UpdateCard(ctx, ka(3), core.CardPatch{SetBranch: true, Branch: new(b)}, human)
		wantCode(t, err, core.Invalid)
		_, err = s.LinkCard(ctx, ka(3), new(b), nil, claude)
		wantCode(t, err, core.Invalid)
	}
	for _, p := range badPRs {
		_, err := s.UpdateCard(ctx, ka(3), core.CardPatch{SetPR: true, PR: new(p)}, human)
		wantCode(t, err, core.Invalid)
		_, err = s.LinkCard(ctx, ka(3), nil, new(p), claude)
		wantCode(t, err, core.Invalid)
	}
	if _, err := s.UpdateCard(ctx, ka(3), core.CardPatch{SetBranch: true, Branch: new(strings.Repeat("b", core.MaxBranch))}, human); err != nil {
		t.Fatalf("branch at the limit: %v", err)
	}
	if c, _ := s.GetCard(ctx, ka(3)); len(c.Activity) != 5 {
		t.Fatalf("rejected links logged activity: %+v", c.Activity)
	}
}

func TestReopenKeepsPragmas(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	var fk int
	if err := again.db.QueryRow(again.q("PRAGMA foreign_keys")).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
	var mode string
	if err := again.db.QueryRow(again.q("PRAGMA journal_mode")).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %s, %v", mode, err)
	}
}

func TestOpenEscapesPath(t *testing.T) {
	sqliteOnly(t)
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
	addRepo(t, s, repoA, "a")
	var fk int
	if err := s.db.QueryRow(s.q("PRAGMA foreign_keys")).Scan(&fk); err != nil || fk != 1 {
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
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	addRepo(t, s, repoA, "a")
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
	sqliteOnly(t)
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

func TestReady(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.Ready(ctx); err != nil {
		t.Fatalf("Ready = %v, want nil", err)
	}
	want, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, true)"); err != nil {
		t.Fatal(err)
	}
	err = s.Ready(ctx)
	if err == nil || !strings.Contains(err.Error(), "9999") || !strings.Contains(err.Error(), fmt.Sprint(want)) {
		t.Fatalf("Ready after schema drift = %v, want an error naming 9999 and %d", err, want)
	}
	s.Close()
	if err := s.Ready(ctx); err == nil {
		t.Fatal("Ready on a closed store = nil, want an error")
	}
}

func TestMigrationKeepsPickLease(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	fsys, err := fs.Sub(migrations.FS, "sqlite")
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
	at := time.Now().UTC().Format(core.TimeLayout)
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
		run  func(t *testing.T, s *SQL, over bool) error
	}
	n := func(over bool, limit int) int {
		if over {
			return limit + 1
		}
		return limit
	}
	checks := []check{
		{"repo name", func(t *testing.T, s *SQL, over bool) error {
			_, err := s.CreateRepo(ctx, core.NewRepo{URL: testURL("0000000F"), Name: text(n(over, core.MaxRepoName))})
			return err
		}},
		{"create subject", func(t *testing.T, s *SQL, over bool) error {
			_, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: text(n(over, core.MaxSubject))}, human)
			return err
		}},
		{"create summary", func(t *testing.T, s *SQL, over bool) error {
			_, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "x", Summary: text(n(over, core.MaxSummary))}, human)
			return err
		}},
		{"create ac items", func(t *testing.T, s *SQL, over bool) error {
			_, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "x", AC: list(n(over, core.MaxACItems), 1)}, human)
			return err
		}},
		{"create ac item", func(t *testing.T, s *SQL, over bool) error {
			_, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "x", AC: list(2, n(over, core.MaxACItem))}, human)
			return err
		}},
		{"patch subject", func(t *testing.T, s *SQL, over bool) error {
			_, err := s.UpdateCard(ctx, ka(3), core.CardPatch{Subject: new(text(n(over, core.MaxSubject)))}, human)
			return err
		}},
		{"patch summary", func(t *testing.T, s *SQL, over bool) error {
			_, err := s.UpdateCard(ctx, ka(3), core.CardPatch{Summary: new(text(n(over, core.MaxSummary)))}, human)
			return err
		}},
		{"patch ac items", func(t *testing.T, s *SQL, over bool) error {
			ac := list(n(over, core.MaxACItems), 1)
			_, err := s.UpdateCard(ctx, ka(3), core.CardPatch{AC: &ac}, human)
			return err
		}},
		{"patch ac item", func(t *testing.T, s *SQL, over bool) error {
			ac := list(2, n(over, core.MaxACItem))
			_, err := s.UpdateCard(ctx, ka(3), core.CardPatch{AC: &ac}, human)
			return err
		}},
		{"comment", func(t *testing.T, s *SQL, over bool) error {
			_, err := s.Comment(ctx, ka(3), text(n(over, core.MaxEventText)), human)
			return err
		}},
		{"close", func(t *testing.T, s *SQL, over bool) error {
			_, err := s.CloseCard(ctx, ka(3), text(n(over, core.MaxEventText)), human)
			return err
		}},
		{"unblock", func(t *testing.T, s *SQL, over bool) error {
			setStatus(t, s, ka(3), "blocked")
			_, err := s.Unblock(ctx, ka(3), "processing", text(n(over, core.MaxEventText)), human)
			return err
		}},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			if err := c.run(t, fixture(t), false); err != nil {
				t.Fatalf("at limit: %v", err)
			}
			s := fixture(t)
			wantCode(t, c.run(t, s, true), core.Invalid)
			c3, _ := s.GetCard(ctx, ka(3))
			if len(c3.Activity) != 1 {
				t.Fatalf("rejected write logged activity: %+v", c3.Activity)
			}
		})
	}
}

// TestSummaryAndACStoredAsMeasured: the limits count the trimmed text, so the trimmed text is
// what a card keeps, and an exported board never holds a summary or AC item past its limit.
func TestSummaryAndACStoredAsMeasured(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	summary := "\n" + strings.Repeat("s", core.MaxSummary) + strings.Repeat(" ", 50)
	item := "  " + strings.Repeat("a", core.MaxACItem) + "\n"
	card, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "x", Summary: summary, AC: []string{item}}, human)
	if err != nil {
		t.Fatal(err)
	}
	want := func(c core.Card) {
		t.Helper()
		if c.Summary != strings.TrimSpace(summary) || len(c.AC) != 1 || c.AC[0] != strings.TrimSpace(item) {
			t.Fatalf("stored summary of %d bytes, ac %q", len(c.Summary), c.AC)
		}
	}
	want(card)
	ac := []string{item}
	card, err = s.UpdateCard(ctx, ka(3), core.CardPatch{Summary: &summary, AC: &ac}, human)
	if err != nil {
		t.Fatal(err)
	}
	want(card)
	again, err := s.UpdateCard(ctx, ka(3), core.CardPatch{Summary: new(strings.TrimSpace(summary))}, human)
	if err != nil || len(again.Activity) != len(card.Activity) {
		t.Fatalf("the trimmed summary again is a change: %+v, %v", again.Activity, err)
	}
}

var (
	agentA = core.Actor{Kind: "agent", Name: "claude"}
	agentB = core.Actor{Kind: "agent", Name: "codex"}
)

func giveAC(t *testing.T, s *SQL, key string) {
	t.Helper()
	if _, err := s.UpdateCard(context.Background(), key, core.CardPatch{AC: &[]string{"works"}}, human); err != nil {
		t.Fatalf("giveAC: %v", err)
	}
}

// queue moves an initial task or bug to queued, as a human would.
func queue(t *testing.T, s *SQL, key string) {
	t.Helper()
	if _, err := s.QueueCard(context.Background(), key, "", human); err != nil {
		t.Fatalf("QueueCard %s: %v", key, err)
	}
}

func mustPick(t *testing.T, s *SQL, key string, by core.Actor) core.Card {
	t.Helper()
	c, err := s.PickCard(context.Background(), key, nil, by)
	if err != nil {
		t.Fatalf("PickCard %s: %v", key, err)
	}
	return c
}

// hold picks key as by and returns by carrying its pick token, for the holder actions.
func hold(t *testing.T, s *SQL, key string, by core.Actor) core.Actor {
	t.Helper()
	by.Token = mustPick(t, s, key, by).PickToken
	return by
}

func plusMinutes(t *testing.T, at string, m int) string {
	t.Helper()
	ts, err := time.Parse(core.TimeLayout, at)
	if err != nil {
		t.Fatal(err)
	}
	return ts.Add(time.Duration(m) * time.Minute).Format(core.TimeLayout)
}

func syncRules(t *testing.T, s *SQL, yaml string) core.Rules {
	t.Helper()
	repo, _, _, _ := core.ParseRules([]byte(yaml))
	if repo == "" {
		repo = repoA
	}
	_, r, err := s.SyncRules(context.Background(), repo, []byte(yaml), core.SourceAgent, agentA)
	if err != nil {
		t.Fatalf("SyncRules: %v", err)
	}
	return r
}

func TestPickCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))

	card, err := s.PickCard(ctx, ka(3), nil, core.Actor{Kind: "agent", Name: "  claude "})
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Pick == nil || card.Pick.Agent != "claude" || card.Pick.At != e.At || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("pick = %+v, event = %+v", card.Pick, e)
	}
	if card.Status != "queued" || e.Kind != "pick" || e.Actor != agentA || card.UpdatedAt != e.At {
		t.Fatalf("card = %+v, event = %+v", card, e)
	}
	_, err = s.PickCard(ctx, ka(3), nil, agentB)
	wantCode(t, err, core.Conflict)
	_, err = s.PickCard(ctx, ka(3), nil, agentA)
	wantCode(t, err, core.Conflict)

	_, err = s.PickCard(ctx, ka(1), nil, agentA)
	wantCode(t, err, core.Forbidden)
	_, err = s.PickCard(ctx, ka(2), nil, agentA)
	wantCode(t, err, core.Forbidden)
	_, err = s.PickCard(ctx, ka(4), nil, agentA)
	wantCode(t, err, core.Forbidden)
	if err == nil || !strings.Contains(err.Error(), "queue it first") {
		t.Fatalf("initial pick err = %v", err)
	}
	if c, _ := s.GetCard(ctx, ka(4)); c.Status != "initial" || c.Pick != nil {
		t.Fatalf("refused initial pick changed the card: %+v", c)
	}
	for _, st := range []string{"merged", "closed", "blocked"} {
		setStatus(t, s, ka(4), st)
		_, err = s.PickCard(ctx, ka(4), nil, agentA)
		wantCode(t, err, core.Forbidden)
	}
	for _, st := range []string{"planning", "processing", "verifying"} {
		setStatus(t, s, ka(5), st)
		c := mustPick(t, s, ka(5), agentA)
		if c.Status != st || c.Pick == nil {
			t.Fatalf("%s: card = %+v", st, c)
		}
		if _, err := s.ReleaseCard(ctx, ka(5), "", core.Actor{Kind: "agent", Name: "claude", Token: c.PickToken}); err != nil {
			t.Fatal(err)
		}
	}

	for _, by := range []core.Actor{human, {Kind: "agent"}, {Kind: "agent", Name: " "}, {Kind: "agent", Name: strings.Repeat("a", core.MaxAgentName+1)}} {
		_, err = s.PickCard(ctx, ka(8), nil, by)
		wantCode(t, err, core.Invalid)
	}
	queue(t, s, ka(8))
	mustPick(t, s, ka(8), core.Actor{Kind: "agent", Name: strings.Repeat("é", core.MaxAgentName)})
	_, err = s.PickCard(ctx, ka(99), nil, agentA)
	wantCode(t, err, core.NotFound)
}

func TestPickMissingACBlocks(t *testing.T) {
	s := fixture(t)

	queue(t, s, ka(3))
	card := mustPick(t, s, ka(3), agentA)
	e := last(card)
	if card.Status != "blocked" || card.Pick != nil {
		t.Fatalf("card = %+v", card)
	}
	if e.Kind != "block" || e.From != "queued" || e.To != "blocked" || e.Text != "missing acceptance criteria" || e.Actor != agentA {
		t.Fatalf("event = %+v", e)
	}

	setStatus(t, s, ka(4), "planning")
	if c := mustPick(t, s, ka(4), agentA); c.Status != "planning" || c.Pick == nil {
		t.Fatalf("planning card without AC = %+v", c)
	}

	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nblocked:\n  on_missing_ac: false\n")
	queue(t, s, ka(5))
	if c := mustPick(t, s, ka(5), agentA); c.Status != "queued" || c.Pick == nil {
		t.Fatalf("on_missing_ac false = %+v", c)
	}
}

func TestHolderOnly(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	setStatus(t, s, ka(3), "verifying")

	refused := map[string]func(by core.Actor) error{
		"status":  func(by core.Actor) error { _, err := s.SetStatus(ctx, ka(3), "processing", "x", by); return err },
		"comment": func(by core.Actor) error { _, err := s.Comment(ctx, ka(3), "x", by); return err },
		"block":   func(by core.Actor) error { _, err := s.BlockCard(ctx, ka(3), "x", "", by); return err },
		"close":   func(by core.Actor) error { _, err := s.CloseCard(ctx, ka(3), "x", by); return err },
		"release": func(by core.Actor) error { _, err := s.ReleaseCard(ctx, ka(3), "", by); return err },
		"renew":   func(by core.Actor) error { _, err := s.RenewCard(ctx, ka(3), by); return err },
		"fail":    func(by core.Actor) error { _, err := s.FailVerify(ctx, ka(3), "x", by); return err },
		"pass":    func(by core.Actor) error { _, err := s.PassCard(ctx, ka(3), "x", by); return err },
		"link":    func(by core.Actor) error { _, err := s.LinkCard(ctx, ka(3), new("feat/x"), nil, by); return err },
	}
	for name, run := range refused {
		wantCode(t, run(agentB), core.Forbidden)
		if c, _ := s.GetCard(ctx, ka(3)); c.Status != "verifying" || c.Pick == nil || c.Pick.Agent != "claude" {
			t.Fatalf("%s by non-holder changed the card: %+v", name, c)
		}
	}
	_, err := s.Comment(ctx, ka(8), "x", claude)
	wantCode(t, err, core.Forbidden)

	before, _ := s.GetCard(ctx, ka(3))
	card, err := s.Comment(ctx, ka(3), "looks fine", human)
	if err != nil {
		t.Fatal(err)
	}
	if card.Pick.LeaseUntil != before.Pick.LeaseUntil {
		t.Fatalf("human comment renewed the lease: %s -> %s", before.Pick.LeaseUntil, card.Pick.LeaseUntil)
	}
	card, err = s.Comment(ctx, ka(3), " progress ", claude)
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
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)

	_, err := s.SetStatus(ctx, ka(3), "verifying", "skip", claude)
	wantCode(t, err, core.Invalid)
	_, err = s.SetStatus(ctx, ka(3), "planning", " ", claude)
	wantCode(t, err, core.Invalid)

	for _, step := range [][2]string{{"queued", "planning"}, {"planning", "processing"}, {"processing", "verifying"}, {"verifying", "processing"}} {
		card, err := s.SetStatus(ctx, ka(3), step[1], "to "+step[1], claude)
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
	for _, to := range []string{"merged", "closed", "blocked", "initial", "queued", "bogus"} {
		_, err = s.SetStatus(ctx, ka(3), to, "x", claude)
		wantCode(t, err, core.Invalid)
	}
}

func TestLeaseExpiry(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	if _, err := s.SetStatus(ctx, ka(3), "planning", "plan", claude); err != nil {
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
	list, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if list[2].Key != ka(3) || list[2].Pick != nil {
		t.Fatalf("listed = %+v", list[2])
	}
	_, err = s.SetStatus(ctx, ka(3), "processing", "late", claude)
	wantCode(t, err, core.Forbidden)
	if _, err := s.Comment(ctx, ka(3), "ping", human); err != nil {
		t.Fatal(err)
	}
	var agent sql.NullString
	if err := s.db.QueryRow(s.q("SELECT pick_agent FROM cards WHERE key = ?"), ka(3)).Scan(&agent); err != nil || agent.Valid {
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
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)

	clock.advance(20 * time.Minute)
	card, err := s.RenewCard(ctx, ka(3), claude)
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
	queue(t, s, ka(4))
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
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)

	_, err := s.LinkCard(ctx, ka(3), nil, nil, claude)
	wantCode(t, err, core.Invalid)
	_, err = s.LinkCard(ctx, ka(3), new("feat/x"), nil, human)
	wantCode(t, err, core.Invalid)

	clock.advance(20 * time.Minute)
	card, err := s.LinkCard(ctx, ka(3), new(" feat/x "), nil, claude)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if e.Kind != "link" || e.Text != "Branch set to feat/x" || e.Actor != agentA ||
		card.Branch == nil || *card.Branch != "feat/x" || card.PR != nil || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("event = %+v, card = %+v", e, card)
	}

	card, err = s.LinkCard(ctx, ka(3), nil, new("https://github.com/cmj/cardout/pull/7"), claude)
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
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	_, err := s.FailVerify(ctx, ka(3), "x", claude)
	wantCode(t, err, core.Invalid)
	setStatus(t, s, ka(3), "verifying")
	_, err = s.FailVerify(ctx, ka(3), "", claude)
	wantCode(t, err, core.Invalid)

	for i := 1; i <= 3; i++ {
		card, err := s.FailVerify(ctx, ka(3), fmt.Sprintf("fail %d", i), claude)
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
			if _, err := s.SetStatus(ctx, ka(3), "verifying", "retry", claude); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPassCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	_, err := s.PassCard(ctx, ka(3), "ok", claude)
	wantCode(t, err, core.Invalid)
	setStatus(t, s, ka(3), "verifying")

	card, err := s.PassCard(ctx, ka(3), "all green", claude)
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Status != "verifying" || card.Pick == nil || e.Kind != "pass" || e.Text != "all green" ||
		card.PassedAt == nil || *card.PassedAt != e.At || card.MergeDueAt == nil || *card.MergeDueAt != e.At ||
		card.MergeChecks != 0 || card.Pick.LeaseUntil != plusMinutes(t, e.At, 30) {
		t.Fatalf("card = %+v, event = %+v", card, e)
	}

	card, err = s.SetStatus(ctx, ka(3), "processing", "change request", claude)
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
	held := map[string]core.Actor{}
	for _, k := range []string{ka(3), ka(4), ka(5)} {
		giveAC(t, s, k)
		queue(t, s, k)
		held[k] = hold(t, s, k, agentA)
	}

	_, err := s.BlockCard(ctx, ka(3), " ", "", held[ka(3)])
	wantCode(t, err, core.Invalid)
	card, err := s.BlockCard(ctx, ka(3), "needs a decision", "", held[ka(3)])
	if err != nil {
		t.Fatal(err)
	}
	e := last(card)
	if card.Status != "blocked" || card.Pick != nil || e.Kind != "block" || e.From != "queued" || e.To != "blocked" || e.Text != "needs a decision" {
		t.Fatalf("block: card = %+v, event = %+v", card, e)
	}

	card, err = s.ReleaseCard(ctx, ka(4), "", held[ka(4)])
	if err != nil {
		t.Fatal(err)
	}
	if e := last(card); card.Pick != nil || card.Status != "queued" || e.Kind != "release" || e.Text != "Released" {
		t.Fatalf("release: card = %+v, event = %+v", card, e)
	}

	closed, err := s.CloseCard(ctx, ka(5), "duplicate", held[ka(5)])
	if err != nil {
		t.Fatal(err)
	}
	card = closed.Card
	if e := last(card); card.Status != "closed" || card.Pick != nil || e.Kind != "close" || e.Actor != agentA {
		t.Fatalf("close: card = %+v, event = %+v", card, e)
	}
}

func TestUnblockResetsCounters(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	setStatus(t, s, ka(3), "verifying")
	if _, err := s.PassCard(ctx, ka(3), "ok", claude); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FailVerify(ctx, ka(3), "flaky", claude); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(s.q("UPDATE cards SET passed_at = 'x', merge_due_at = 'x', merge_checks = 2 WHERE key = ?"), ka(3)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BlockCard(ctx, ka(3), "stuck", "", claude); err != nil {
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
	root := core.NewTree{Type: "story", Subject: "story", Children: []core.NewTree{
		{Type: "task", Subject: "t1", AC: []string{"a"}},
		{Type: "bug", Subject: "b1"},
		{Type: "task", Subject: "t2"},
	}}
	node, err := s.CreateTree(ctx, repoA, new(ka(1)), root, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if node.Card.Key != ka(9) || *node.Card.Parent != ka(1) || len(node.Children) != 3 ||
		node.Children[0].Card.Key != ka(10) || node.Children[0].Card.AC[0] != "a" ||
		node.Children[1].Card.Key != ka(11) || node.Children[2].Card.Key != ka(12) ||
		len(node.Children[0].Children) != 0 {
		t.Fatalf("node = %+v", node)
	}
	list, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if got := keys(list[8:]); !slices.Equal(got, []string{ka(9), ka(10), ka(11), ka(12)}) {
		t.Fatalf("order = %v", got)
	}
	wantRanks(t, list)

	bad := core.NewTree{Type: "story", Subject: "ok", Children: []core.NewTree{{Type: "task", Subject: "ok"}, {Type: "nope", Subject: "x"}}}
	_, err = s.CreateTree(ctx, repoA, nil, bad, agentA)
	wantCode(t, err, core.Invalid)
	if after, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA}); len(after) != 12 {
		t.Fatalf("failed tree left %d cards", len(after))
	}
	_, err = s.CreateTree(ctx, repoA, new(kb(1)), core.NewTree{Type: "task", Subject: "x"}, agentA)
	wantCode(t, err, core.CrossRepo)
}

func TestFileTrees(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	count := func() int {
		list, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
		return len(list)
	}
	roots := []core.NewTree{
		{Type: "story", Subject: "s1", Children: []core.NewTree{{Type: "task", Subject: "t1"}}},
		{Type: "story", Subject: "s2"},
	}

	nodes, err := s.FileTrees(ctx, repoA, new(ka(1)), roots, false, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[0].Card.Key != ka(9) || nodes[0].Children[0].Card.Key != ka(10) || nodes[1].Card.Key != ka(11) ||
		nodes[0].Children[0].Card.Status != "initial" || nodes[1].Card.Status != "initial" {
		t.Fatalf("nodes = %+v", nodes)
	}

	// queue: the task and the empty story move to queued, the story with a task follows it
	nodes, err = s.FileTrees(ctx, repoA, new(ka(1)), roots, true, human)
	if err != nil {
		t.Fatal(err)
	}
	task, empty := nodes[0].Children[0].Card, nodes[1].Card
	for _, c := range []core.Card{task, empty} {
		if ev := last(full(t, s, c)); c.Status != "queued" || ev.Kind != "queue" || ev.Actor != human {
			t.Errorf("queued card = %+v", c)
		}
	}
	if last(full(t, s, nodes[0].Card)).Kind == "queue" {
		t.Errorf("a story with cards beneath it was queued itself: %+v", nodes[0].Card)
	}

	// one bad root files none; only a person queues; no roots, or too many cards, is invalid
	n := count()
	_, err = s.FileTrees(ctx, repoA, new(ka(1)), []core.NewTree{roots[0], {Type: "task", Subject: "misplaced"}}, false, human)
	wantCode(t, err, core.Invalid)
	_, err = s.FileTrees(ctx, repoA, new(ka(1)), roots, true, agentA)
	wantCode(t, err, core.Forbidden)
	_, err = s.FileTrees(ctx, repoA, new(ka(1)), nil, false, human)
	wantCode(t, err, core.Invalid)
	wide := core.NewTree{Type: "story", Subject: "wide"}
	for range core.MaxTreeNodes / 2 {
		wide.Children = append(wide.Children, core.NewTree{Type: "task", Subject: "t"})
	}
	_, err = s.FileTrees(ctx, repoA, new(ka(1)), []core.NewTree{wide, wide}, false, human)
	wantCode(t, err, core.Invalid)
	if after := count(); after != n {
		t.Fatalf("rejected requests left %d cards, want %d", after, n)
	}
}

func TestBadFieldBeatsBadParent(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(6), "closed")
	for _, parent := range []string{"CO-" + repoA + "-99", kb(1), ka(6)} {
		_, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "nope", Subject: "x", Parent: new(parent)}, human)
		wantCode(t, err, core.Invalid)
		tree := core.NewTree{Type: "story", Subject: "ok", Children: []core.NewTree{{Type: "task", Subject: " "}}}
		_, err = s.CreateTree(ctx, repoA, new(parent), tree, agentA)
		wantCode(t, err, core.Invalid)
	}
	_, err := s.CreateCard(ctx, core.NewCard{Repo: "00000000", Type: "task", Subject: "x", Place: "middle"}, human)
	if err == nil || !strings.Contains(err.Error(), "unknown repository") {
		t.Fatalf("err = %v, want unknown repository", err)
	}
}

func TestCreateTreeLimits(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	chain := func(depth int) core.NewTree {
		n := core.NewTree{Type: "task", Subject: "leaf"}
		for level := depth - 1; level > 0; level-- {
			n = core.NewTree{Type: []string{"epic", "story", "task"}[min(level, 3)-1], Subject: "level", Children: []core.NewTree{n}}
		}
		return n
	}
	wide := func(nodes int) core.NewTree {
		root := core.NewTree{Type: "story", Subject: "root"}
		for range nodes - 1 {
			root.Children = append(root.Children, core.NewTree{Type: "task", Subject: "t"})
		}
		return root
	}

	if _, err := s.CreateTree(ctx, repoA, nil, chain(core.MaxTreeDepth), agentA); err != nil {
		t.Fatalf("depth %d: %v", core.MaxTreeDepth, err)
	}
	_, err := s.CreateTree(ctx, repoA, nil, chain(core.MaxTreeDepth+1), agentA)
	wantCode(t, err, core.Invalid)

	if _, err := s.CreateTree(ctx, repoA, nil, wide(core.MaxTreeNodes), agentA); err != nil {
		t.Fatalf("%d nodes: %v", core.MaxTreeNodes, err)
	}
	_, err = s.CreateTree(ctx, repoA, nil, wide(core.MaxTreeNodes+1), agentA)
	wantCode(t, err, core.Invalid)

	list, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if want := 8 + core.MaxTreeDepth + core.MaxTreeNodes; len(list) != want {
		t.Fatalf("cards = %d, want %d", len(list), want)
	}
	wantRanks(t, list)
}

func TestSyncRules(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	r, err := s.GetRules(ctx, repoA)
	if err != nil || !reflect.DeepEqual(r, core.DefaultRules()) {
		t.Fatalf("rules before sync = %+v, %v", r, err)
	}
	_, err = s.GetRules(ctx, "00000000")
	wantCode(t, err, core.Invalid)

	text := "version: 1\nrepo:\n  hash: " + strings.ToLower(repoA) + "\n  name: renamed\nverify:\n  - make test\nhandle_time: 1h\n"
	repo, r, err := s.SyncRules(ctx, repoA, []byte(text), core.SourceAgent, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if repo.Hash != repoA || repo.Name != "renamed" || r.HandleTime != 60 || !slices.Equal(r.Verify, []string{"make test"}) {
		t.Fatalf("repo = %+v, rules = %+v", repo, r)
	}
	if got, _ := s.GetRules(ctx, repoA); !reflect.DeepEqual(got, r) {
		t.Fatalf("GetRules = %+v, want %+v", got, r)
	}
	if got, _ := s.GetRules(ctx, repoB); !reflect.DeepEqual(got, core.DefaultRules()) {
		t.Fatalf("other repo rules = %+v", got)
	}
	repo, _, err = s.SyncRules(ctx, repoA, []byte(text), core.SourceAgent, agentB)
	if err != nil || repo.Name != "renamed" {
		t.Fatalf("resync = %+v, %v", repo, err)
	}

	rows, err := s.db.Query(s.q("SELECT actor_kind, actor_name, old_rules, new_rules FROM repo_rules_log WHERE repo = ? ORDER BY seq"), repoA)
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
	if err := s.db.QueryRow(s.q("SELECT synced_by FROM repo_rules WHERE repo = ?"), repoA).Scan(&by); err != nil || by != "codex" {
		t.Fatalf("synced_by = %s, %v", by, err)
	}

	_, _, err = s.SyncRules(ctx, repoA, []byte("version: 1\nrepo:\n  hash: "+repoA+"\nhandle_time: 1m\n"), core.SourceAgent, agentA)
	wantCode(t, err, core.Invalid)
	_, _, err = s.SyncRules(ctx, "00000000", []byte(text), core.SourceAgent, agentA)
	wantCode(t, err, core.Invalid)
	_, _, err = s.SyncRules(ctx, repoA, []byte(text), "web", agentA)
	wantCode(t, err, core.Invalid)
	_, _, err = s.SyncRules(ctx, repoA, []byte(text), core.SourceAgent, human)
	wantCode(t, err, core.Invalid)
	var n int
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM repo_rules_log")).Scan(&n); err != nil || n != 2 {
		t.Fatalf("log rows = %d, %v", n, err)
	}
}

func TestLegacyRulesReadAsPrivate(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	legacy := `{"defaultBranch":"trunk","trailer":"Cardout","verify":[],"maxRetries":3,"onMissingAc":true,"handleTimeMinutes":30,"mergeIntervalMinutes":15,"mergeLimit":5}`
	if _, err := s.db.Exec(s.q("INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES (?, ?, '2026-01-01T00:00:00Z', 'claude')"), repoA, legacy); err != nil {
		t.Fatal(err)
	}
	r, err := s.GetRules(ctx, repoA)
	if err != nil || r.Visibility != "private" || r.Parallel != 3 || r.DefaultBranch != "trunk" || r.AutoMerge || r.AutoQueuedBy != "human" || r.MergeMethod != "merge" || r.Language != "" || r.Skills == nil || len(r.Skills) != 0 {
		t.Fatalf("rules = %+v, %v", r, err)
	}
	if _, r, err = s.SyncRules(ctx, repoA, []byte("version: 1\nrepo:\n  hash: "+repoA+"\nseo:\n  visibility: public\nagents:\n  parallel: 6\n"), core.SourceRemote, agentA); err != nil || r.Visibility != "public" || r.Parallel != 6 {
		t.Fatalf("sync = %+v, %v", r, err)
	}
	if r, err = s.GetRules(ctx, repoA); err != nil || r.Visibility != "public" || r.Parallel != 6 || r.AutoMerge {
		t.Fatalf("rules after sync = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nagents:\n  auto_merge: true\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || !r.AutoMerge {
		t.Fatalf("rules after auto_merge true = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\nagents:\n  merge_method: squash\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.MergeMethod != "squash" {
		t.Fatalf("rules after merge_method squash = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\nagents:\n  auto_queued_by: any\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.AutoQueuedBy != "any" {
		t.Fatalf("rules after auto_queued_by any = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.AutoQueuedBy != "human" {
		t.Fatalf("rules after dropping auto_queued_by = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\nagents:\n  language: zh-TW\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.Language != "zh-TW" {
		t.Fatalf("rules after language zh-TW = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.Language != "" {
		t.Fatalf("rules after dropping language = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\nagents:\n  skills: [wisdom:code, wisdom:review]\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || !slices.Equal(r.Skills, []string{"wisdom:code", "wisdom:review"}) {
		t.Fatalf("rules after skills = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.Skills == nil || len(r.Skills) != 0 {
		t.Fatalf("rules after dropping skills = %+v, %v", r, err)
	}
}

// passed picks key, moves it to verifying and passes it.
func passed(t *testing.T, s *SQL, key string) core.Card {
	t.Helper()
	giveAC(t, s, key)
	queue(t, s, key)
	claude := hold(t, s, key, agentA)
	setStatus(t, s, key, "verifying")
	c, err := s.PassCard(context.Background(), key, "ok", claude)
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
	mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "task 9"})
	queue(t, s, ka(9))
	if _, err := s.db.Exec(s.q("UPDATE cards SET merge_due_at = '2099-01-01T00:00:00.000Z' WHERE key = ?"), ka(7)); err != nil {
		t.Fatal(err)
	}

	due, open, err := s.MergeDue(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys(due), []string{ka(3)}) || !slices.Equal(open, []string{ka(3), ka(7), ka(9)}) {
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
	wantCode(t, err, core.Invalid)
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
	want := core.MergeResult{
		Merged:    []string{ka(3), ka(7)},
		Counted:   []string{ka(4)},
		Blocked:   []string{},
		Skipped:   []string{ka(8), ka(2), kb(1), ka(99), ka(5)},
		Restarted: []string{},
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
	wantCode(t, err, core.Invalid)
	_, err = s.MergeReport(ctx, "00000000", nil, nil, agentA)
	wantCode(t, err, core.Invalid)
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

	queue(t, s, ka(4))
	if st, _ := status(ka(2)); st != "queued" {
		t.Fatalf("story with a queued child = %s", st)
	}
	setStatus(t, s, ka(4), "planning")
	if st, _ := status(ka(2)); st != "queued" {
		t.Fatalf("story with a started child = %s", st)
	}
	if st, _ := status(ka(1)); st != "queued" {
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
	for _, k := range []string{ka(2), ka(6)} {
		if st, _ := status(k); st != "verifying" {
			t.Fatalf("story %s of done children = %s, want verifying", k, st)
		}
	}
	if st, _ := status(ka(1)); st != "queued" {
		t.Fatalf("epic of verifying stories = %s, want queued", st)
	}
	setStatus(t, s, ka(2), "merged")
	setStatus(t, s, ka(6), "merged")
	if st, _ := status(ka(1)); st != "verifying" {
		t.Fatalf("epic of merged stories = %s, want verifying", st)
	}
	setStatus(t, s, ka(1), "processing")
	if st, _ := status(ka(1)); st != "verifying" {
		t.Fatalf("stored non-outcome status leaked: %s", st)
	}
	setStatus(t, s, ka(1), "blocked")
	if st, _ := status(ka(1)); st != "blocked" {
		t.Fatalf("epic blocked by its goal verification = %s", st)
	}

	setStatus(t, s, ka(6), "closed")
	setStatus(t, s, ka(7), "processing")
	setStatus(t, s, ka(8), "processing")
	if st, d := status(ka(6)); st != "closed" || d {
		t.Fatalf("stored closed story = %s, %v", st, d)
	}

	tree, _ := s.Tree(ctx, ka(1))
	anc, _ := s.Ancestors(ctx, ka(3))
	list, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA, Type: []string{"epic"}})
	if tree.Card.Status != "queued" || anc[0].Status != "queued" || anc[1].Status != "merged" ||
		list[0].Status != "queued" || !list[0].Derived {
		t.Fatalf("tree = %s, ancestors = %+v, list = %+v", tree.Card.Status, anc, list)
	}
	counts, _ := s.Counts(ctx, repoA)
	if counts["processing"] != 2 || counts["queued"] != 1 || counts["blocked"] != 0 || counts["merged"] != 2 || counts["closed"] != 3 {
		t.Fatalf("counts = %v", counts)
	}

	for _, k := range []string{ka(1), ka(2)} {
		_, err := s.PickCard(ctx, k, nil, agentA)
		wantCode(t, err, core.Forbidden)
	}
}

func TestClosedParent(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(6), "closed")
	setStatus(t, s, ka(8), "closed")

	_, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "x", Parent: new(ka(6))}, human)
	wantCode(t, err, core.Forbidden)
	_, err = s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "bug", Subject: "x", Parent: new(ka(8))}, human)
	wantCode(t, err, core.Forbidden)
	_, err = s.CreateTree(ctx, repoA, new(ka(6)), core.NewTree{Type: "task", Subject: "x"}, agentA)
	wantCode(t, err, core.Forbidden)
	_, err = s.UpdateCard(ctx, ka(3), core.CardPatch{SetParent: true, Parent: new(ka(6))}, human)
	wantCode(t, err, core.Forbidden)

	for _, k := range []string{ka(3), ka(4), ka(5)} {
		setStatus(t, s, k, "closed")
	}
	if _, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "x", Parent: new(ka(2))}, human); err != nil {
		t.Fatalf("derived closed parent: %v", err)
	}
	if _, err := s.UpdateCard(ctx, ka(7), core.CardPatch{SetParent: true, Parent: new(ka(2))}, human); err != nil {
		t.Fatalf("re-parent under derived closed: %v", err)
	}
}

func TestPublicRepos(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addRepo(t, s, "C0FFEE00", "cmj/aaa")
	addRepo(t, s, "D00DFEED", "cmj/never-synced")
	addRepo(t, s, "E0E0E0E0", "cmj/private")
	legacy := `{"defaultBranch":"trunk","trailer":"Cardout","verify":[],"maxRetries":3,"onMissingAc":true,"handleTimeMinutes":30,"mergeIntervalMinutes":15,"mergeLimit":5}`
	if _, err := s.db.Exec(s.q("INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES (?, ?, '2026-01-01T00:00:00Z', 'claude')"), repoA, legacy); err != nil {
		t.Fatal(err)
	}
	for hash, v := range map[string]string{repoB: "public", "C0FFEE00": "public", "E0E0E0E0": "private"} {
		if _, _, err := s.SyncRules(ctx, hash, []byte("version: 1\nrepo:\n  hash: "+hash+"\nseo:\n  visibility: "+v+"\n"), core.SourceRemote, agentA); err != nil {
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
		wantCode(t, err, core.NotFound)
	}

	empty := open(t)
	if repos, err := empty.PublicRepos(ctx); err != nil || repos == nil || len(repos) != 0 {
		t.Errorf("empty PublicRepos = %#v, %v, want empty non-nil", repos, err)
	}
}

func TestSyncRulesKeyedByRepo(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	repo, _, err := s.SyncRules(ctx, repoA, []byte("version: 1\nrepo:\n  hash: "+repoB+"\n"), core.SourceAgent, agentA)
	if err != nil || repo.Hash != repoA || repo.RulesHash == nil || *repo.RulesHash != repoB {
		t.Fatalf("mismatched hash sync = %+v, %v", repo, err)
	}
	if got, _ := s.GetRules(ctx, repoB); !reflect.DeepEqual(got, core.DefaultRules()) {
		t.Fatalf("yaml hash repo got rules %+v", got)
	}
	repo, _, err = s.SyncRules(ctx, repoA, []byte("version: 1\nhandle_time: 1h\n"), core.SourceRemote, core.System)
	if err != nil || repo.RulesHash != nil {
		t.Fatalf("hashless sync = %+v, %v", repo, err)
	}
	if r, _ := s.GetRules(ctx, repoA); r.HandleTime != 60 {
		t.Fatalf("rules = %+v", r)
	}
	repo, r, err := s.SyncRules(ctx, repoA, nil, core.SourceRemote, core.System)
	if err != nil || repo.RulesHash != nil || !reflect.DeepEqual(r, core.DefaultRules()) {
		t.Fatalf("missing file sync = %+v, %+v, %v", repo, r, err)
	}
	if got, _ := s.GetRules(ctx, repoA); !reflect.DeepEqual(got, core.DefaultRules()) {
		t.Fatalf("rules after missing file = %+v", got)
	}
	for _, by := range []core.Actor{human, {Kind: "system"}, {Kind: "web", Name: "x"}} {
		_, _, err = s.SyncRules(ctx, repoA, nil, core.SourceRemote, by)
		wantCode(t, err, core.Invalid)
	}

	rows, err := s.db.Query(s.q("SELECT actor_kind, actor_name, source FROM repo_rules_log WHERE repo = ? ORDER BY seq"), repoA)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var log []string
	for rows.Next() {
		var kind, name, source string
		if err := rows.Scan(&kind, &name, &source); err != nil {
			t.Fatal(err)
		}
		log = append(log, kind+"/"+name+"/"+source)
	}
	if want := []string{"agent/claude/agent", "system/merge-check/remote", "system/merge-check/remote"}; !slices.Equal(log, want) {
		t.Fatalf("log = %v", log)
	}
}

func TestMergeReportBySystem(t *testing.T) {
	s := fixture(t)
	if _, err := s.MergeReport(context.Background(), repoA, nil, nil, core.System); err != nil {
		t.Fatalf("MergeReport by system: %v", err)
	}
	_, err := s.MergeReport(context.Background(), repoA, nil, nil, human)
	wantCode(t, err, core.Invalid)
}

func testBox(t *testing.T, master string) *secret.Box {
	t.Helper()
	b, err := secret.New(master)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRepoTokens(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg, WithSecret(testBox(t, strings.Repeat("k", 32))))

	r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj/private", Token: new(" ghp_secret ")})
	if err != nil || !r.HasToken {
		t.Fatalf("CreateRepo with token = %+v, %v", r, err)
	}
	if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "ghp_secret" {
		t.Fatalf("RepoToken = %q, %v", tok, err)
	}
	var stored []byte
	if err := s.db.QueryRow(s.q("SELECT token_cipher FROM repos WHERE hash = ?"), r.Hash).Scan(&stored); err != nil || bytes.Contains(stored, []byte("ghp_secret")) {
		t.Fatalf("stored cipher = %q, %v", stored, err)
	}
	listed, _ := s.ListRepos(ctx)
	js, _ := json.Marshal(listed)
	if bytes.Contains(js, []byte("ghp_secret")) || bytes.Contains(js, []byte("cipher")) || !bytes.Contains(js, []byte(`"hasToken":true`)) {
		t.Fatalf("repo JSON = %s", js)
	}

	swapped, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj/swapped", Token: new("other_token")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(s.q("UPDATE repos SET (token_cipher, token_salt, token_nonce) = (SELECT token_cipher, token_salt, token_nonce FROM repos WHERE hash = ?) WHERE hash = ?"),
		r.Hash, swapped.Hash); err != nil {
		t.Fatal(err)
	}
	if tok, err := s.RepoToken(ctx, swapped.Hash); err == nil {
		t.Fatalf("row-swapped token opened: %q", tok)
	}

	plain := addRepo(t, s, repoA, "plain")
	if tok, err := s.RepoToken(ctx, plain.Hash); err != nil || tok != "" || plain.HasToken {
		t.Fatalf("no-token repo = %+v, %q, %v", plain, tok, err)
	}
	_, err = s.RepoToken(ctx, "FFFFFFFF")
	wantCode(t, err, core.NotFound)
	for _, in := range []core.NewRepo{
		{URL: "https://gitlab.com/cmj/x", Token: new("tok")},
		{URL: "https://github.com/cmj/empty", Token: new("  ")},
		{URL: "https://github.com/cmj/long", Token: new(strings.Repeat("t", core.MaxToken+1))},
	} {
		_, err := s.CreateRepo(ctx, in)
		wantCode(t, err, core.Invalid)
	}
	s.Close()

	other := openConfig(t, cfg, WithSecret(testBox(t, strings.Repeat("z", 32))))
	if _, err := other.RepoToken(ctx, r.Hash); err == nil || core.CodeOf(err) != "" {
		t.Fatalf("RepoToken with another secret = %v, want a plain error", err)
	}

	none := open(t)
	_, err = none.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj/x", Token: new("tok")})
	wantCode(t, err, core.Invalid)
	if err.Error() != "set CARDOUT_SECRET to store a token" {
		t.Fatalf("no secret = %q", err)
	}
	if repos, _ := none.ListRepos(ctx); len(repos) != 0 {
		t.Fatalf("refused token stored a repo: %+v", repos)
	}
}

// legacyRepo inserts a repo the way an older version did: no URL.
func legacyRepo(t *testing.T, s *SQL, hash string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, name, next_id) VALUES (?, 'legacy', 1)"), hash); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRepo(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, WithSecret(testBox(t, strings.Repeat("k", 32))))
	legacyRepo(t, s, repoA)
	other := addRepo(t, s, repoB, "other")

	r, err := s.getRepo(ctx, s.db, repoA)
	if err != nil || r.URL != nil || r.ReadStatus != core.ReadNoURL {
		t.Fatalf("legacy = %+v, %v", r, err)
	}
	_, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetToken: true, Token: new("tok")})
	wantCode(t, err, core.Invalid)
	_, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetURL: true, URL: *other.URL})
	wantCode(t, err, core.Conflict)

	r, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetURL: true, URL: "git@github.com:CMJ/Legacy.git", SetName: true, Name: " renamed ", SetToken: true, Token: new("tok")})
	if err != nil || r.URL == nil || *r.URL != "https://github.com/cmj/legacy" || r.Name != "renamed" || !r.HasToken || r.ReadStatus != core.ReadUnknown {
		t.Fatalf("set url = %+v, %v", r, err)
	}
	if _, err := s.UpdateRepo(ctx, repoA, core.RepoPatch{SetURL: true, URL: "https://github.com/cmj/legacy.git"}); err != nil {
		t.Fatalf("same URL again: %v", err)
	}
	_, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetURL: true, URL: "https://github.com/cmj/elsewhere"})
	wantCode(t, err, core.Invalid)

	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadUnreadable, Error: "auth"}); err != nil {
		t.Fatal(err)
	}
	r, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetToken: true, Token: new("tok2")})
	if tok, _ := s.RepoToken(ctx, repoA); err != nil || tok != "tok2" || r.ReadStatus != core.ReadUnknown || r.LastReadError != nil {
		t.Fatalf("replace token = %+v, %q, %v", r, tok, err)
	}
	r, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetToken: true})
	if tok, _ := s.RepoToken(ctx, repoA); err != nil || r.HasToken || tok != "" {
		t.Fatalf("clear token = %+v, %q, %v", r, tok, err)
	}

	_, err = s.UpdateRepo(ctx, repoB, core.RepoPatch{SetToken: true, Token: new("tok")})
	wantCode(t, err, core.Invalid) // example.invalid is not GitHub
	_, err = s.UpdateRepo(ctx, "FFFFFFFF", core.RepoPatch{SetName: true, Name: "x"})
	wantCode(t, err, core.NotFound)
}

func TestRenameRepo(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	repo := addRepo(t, s, repoA, "first")
	legacyRepo(t, s, repoB)
	if _, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "kept"}, core.Actor{Kind: "human", Name: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadUnreadable, Error: "auth"}); err != nil {
		t.Fatal(err)
	}

	r, err := s.UpdateRepo(ctx, repoA, core.RepoPatch{SetName: true, Name: "  Renamed  "})
	if err != nil || r.Hash != repoA || r.Name != "Renamed" || r.ReadStatus != core.ReadUnreadable {
		t.Fatalf("rename an unreadable repo = %+v, %v", r, err)
	}
	if c, err := s.GetCard(ctx, "CO-"+repoA+"-1"); err != nil || c.Subject != "kept" {
		t.Fatalf("card after rename = %+v, %v", c, err)
	}

	u, err := core.ParseRepoURL(*repo.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, blank := range []string{"", "   "} {
		r, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetName: true, Name: blank})
		if err != nil || r.Name != u.DisplayName() {
			t.Fatalf("blank %q = %+v, %v, want %q", blank, r, err, u.DisplayName())
		}
	}

	_, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetName: true, Name: strings.Repeat("x", core.MaxRepoName+1)})
	wantCode(t, err, core.Invalid)
	if r, _ := s.getRepo(ctx, s.db, repoA); r.Name != u.DisplayName() {
		t.Fatalf("a refused name changed it to %q", r.Name)
	}
	// A repo without a URL has no owner/repo to go back to.
	_, err = s.UpdateRepo(ctx, repoB, core.RepoPatch{SetName: true, Name: " "})
	wantCode(t, err, core.Invalid)
}

func TestSetRepoReadAndListReadable(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	addRepo(t, s, repoA, "a")
	legacyRepo(t, s, repoB)

	at := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, DefaultBranch: "main", CursorSHA: "abc123", CursorAt: &at}); err != nil {
		t.Fatal(err)
	}
	r, _ := s.getRepo(ctx, s.db, repoA)
	if r.ReadStatus != core.ReadOK || r.DefaultBranch == nil || *r.DefaultBranch != "main" || r.LastReadAt == nil ||
		r.LastReadError != nil || r.CursorSHA != "abc123" || r.CursorAt == nil || !r.CursorAt.Equal(at) {
		t.Fatalf("after ok read = %+v", r)
	}
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadUnreadable, Error: "rate_limited"}); err != nil {
		t.Fatal(err)
	}
	r, _ = s.getRepo(ctx, s.db, repoA)
	if r.ReadStatus != core.ReadUnreadable || r.LastReadError == nil || *r.LastReadError != "rate_limited" ||
		*r.DefaultBranch != "main" || r.CursorSHA != "abc123" || !r.CursorAt.Equal(at) {
		t.Fatalf("after unreadable = %+v", r)
	}
	js, _ := json.Marshal(r)
	if bytes.Contains(js, []byte("abc123")) {
		t.Fatalf("cursor in JSON: %s", js)
	}
	later := at.Add(time.Hour)
	wantCode(t, s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, CursorSHA: "def456"}), core.Invalid)
	wantCode(t, s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, CursorAt: &later}), core.Invalid)
	if r, _ = s.getRepo(ctx, s.db, repoA); r.CursorSHA != "abc123" || !r.CursorAt.Equal(at) {
		t.Fatalf("rejected cursor changed the repo: %+v", r)
	}
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, CursorSHA: "def456", CursorAt: &later}); err != nil {
		t.Fatal(err)
	}
	if r, _ = s.getRepo(ctx, s.db, repoA); r.CursorSHA != "def456" || !r.CursorAt.Equal(later) {
		t.Fatalf("new cursor = %q %v", r.CursorSHA, r.CursorAt)
	}
	wantCode(t, s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadNoURL}), core.Invalid)
	wantCode(t, s.SetRepoRead(ctx, "FFFFFFFF", core.RepoRead{Status: core.ReadOK}), core.NotFound)

	readable, err := s.ListReadable(ctx)
	if err != nil || len(readable) != 1 || readable[0].Hash != repoA {
		t.Fatalf("ListReadable = %+v, %v", readable, err)
	}
	all, _ := s.ListRepos(ctx)
	if len(all) != 2 || all[0].Hash != repoA || all[1].ReadStatus != core.ReadNoURL {
		t.Fatalf("ListRepos = %+v", all)
	}
}

func TestRepoCheckTimes(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	addRepo(t, s, repoA, "a")
	legacyRepo(t, s, repoB)

	r, _ := s.getRepo(ctx, s.db, repoA)
	if r.LastCheckAt != nil || r.NextCheckAt != nil {
		t.Fatalf("never checked = %v, %v", r.LastCheckAt, r.NextCheckAt)
	}
	js, _ := json.Marshal(r)
	if !bytes.Contains(js, []byte(`"lastCheckAt":null`)) || !bytes.Contains(js, []byte(`"nextCheckAt":null`)) {
		t.Fatalf("never-checked JSON: %s", js)
	}

	// The default 15-minute interval before any rules are synced.
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK}); err != nil {
		t.Fatal(err)
	}
	r, _ = s.getRepo(ctx, s.db, repoA)
	if r.LastCheckAt == nil || r.NextCheckAt == nil || *r.LastCheckAt != r.CheckAt.UTC().Format(core.TimeLayout) {
		t.Fatalf("checked = %v, %v (check at %v)", r.LastCheckAt, r.NextCheckAt, r.CheckAt)
	}
	last, _ := time.Parse(core.TimeLayout, *r.LastCheckAt)
	next, _ := time.Parse(core.TimeLayout, *r.NextCheckAt)
	if next.Sub(last) != 15*time.Minute {
		t.Fatalf("default interval = %v", next.Sub(last))
	}

	// The synced rules' interval, on every way a repo is read.
	text := "version: 1\nrepo:\n  hash: " + repoA + "\nmerge_check:\n  interval: 5m\nseo:\n  visibility: public\n"
	if _, _, err := s.SyncRules(ctx, repoA, []byte(text), core.SourceRemote, agentA); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK}); err != nil {
		t.Fatal(err)
	}
	all, _ := s.ListRepos(ctx)
	public, _ := s.PublicRepos(ctx)
	one, _ := s.PublicRepo(ctx, repoA)
	for _, r := range []core.Repo{all[0], public[0], one} {
		if r.LastCheckAt == nil || r.NextCheckAt == nil {
			t.Fatalf("synced = %+v", r)
		}
		last, _ := time.Parse(core.TimeLayout, *r.LastCheckAt)
		next, _ := time.Parse(core.TimeLayout, *r.NextCheckAt)
		if next.Sub(last) != 5*time.Minute {
			t.Fatalf("synced interval = %v", next.Sub(last))
		}
	}
	if all[1].LastCheckAt != nil || all[1].NextCheckAt != nil {
		t.Fatalf("no-url repo = %+v", all[1])
	}

	// An unreadable repository has no check times to show.
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadUnreadable, Error: "network"}); err != nil {
		t.Fatal(err)
	}
	if r, _ = s.getRepo(ctx, s.db, repoA); r.CheckAt == nil || r.LastCheckAt != nil || r.NextCheckAt != nil {
		t.Fatalf("unreadable = %+v", r)
	}
}

func TestMigrationLegacyRepos(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	fsys, err := fs.Sub(migrations.FS, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO repos (hash, name, next_id) VALUES (?, 'old', 4)", repoA); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO repo_rules_log (repo, at, actor_kind, actor_name, new_rules) VALUES (?, 'x', 'agent', 'claude', '{}')", repoA); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	var source string
	if err := db.QueryRow("SELECT source FROM repo_rules_log").Scan(&source); err != nil || source != "agent" {
		t.Fatalf("log source = %q, %v", source, err)
	}
	if _, err := p.DownTo(ctx, 2); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	repos, err := s.ListRepos(ctx)
	want := []core.Repo{{Hash: repoA, Name: "old", NextID: 4, ReadStatus: core.ReadNoURL, TokenSource: core.TokenNone}}
	if err != nil || !reflect.DeepEqual(repos, want) {
		t.Fatalf("ListRepos = %+v, %v; want %+v", repos, err, want)
	}
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, name, url) VALUES ('0000000A', 'x', 'https://h/a/b'), ('0000000B', 'y', 'https://h/a/b')")); err == nil {
		t.Fatal("duplicate url stored")
	}
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, name) VALUES ('0000000A', 'x'), ('0000000B', 'y')")); err != nil {
		t.Fatalf("two legacy repos: %v", err)
	}
}

func TestSetVerifyBase(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if c, _ := s.GetCard(ctx, ka(3)); c.VerifyBase != nil {
		t.Fatalf("new card verifyBase = %v", *c.VerifyBase)
	}
	before, _ := s.GetCard(ctx, ka(3))
	sha1, sha256 := strings.Repeat("a1", 20), strings.Repeat("0f", 32)
	for _, sha := range []string{sha1, sha256} {
		if err := s.SetVerifyBase(ctx, ka(3), &sha); err != nil {
			t.Fatal(err)
		}
		c, _ := s.GetCard(ctx, ka(3))
		if c.VerifyBase == nil || *c.VerifyBase != sha || c.UpdatedAt != before.UpdatedAt || len(c.Activity) != len(before.Activity) {
			t.Fatalf("after SetVerifyBase(%s) = %+v", sha, c)
		}
	}
	setStatus(t, s, ka(3), "blocked")
	if c, _ := s.GetCard(ctx, ka(3)); c.VerifyBase == nil || *c.VerifyBase != sha256 {
		t.Fatalf("status change dropped verifyBase: %+v", c.VerifyBase)
	}
	js, _ := json.Marshal(before)
	if !bytes.Contains(js, []byte(`"verifyBase":null`)) {
		t.Fatalf("card JSON = %s", js)
	}
	if err := s.SetVerifyBase(ctx, ka(3), nil); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.GetCard(ctx, ka(3)); c.VerifyBase != nil {
		t.Fatalf("cleared verifyBase = %v", *c.VerifyBase)
	}
	for _, bad := range []string{"", "abc", strings.Repeat("A1", 20), strings.Repeat("a", 41), strings.Repeat("g", 40)} {
		wantCode(t, s.SetVerifyBase(ctx, ka(3), &bad), core.Invalid)
	}
	wantCode(t, s.SetVerifyBase(ctx, "CO-FFFFFFFF-1", &sha1), core.NotFound)
}

func TestMigrationSessionOwnerEmail(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "cardout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fsys, err := fs.Sub(migrations.FS, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO github_accounts (login, name, avatar_url, token_ct, token_salt, token_nonce, updated_at) VALUES ('octo', '', '', x'00', x'00', x'00', 'x')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO sessions (id_hash, login, created_at, expires_at) VALUES ('h', 'octo', 'a', 'b')"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	var email string
	if err := db.QueryRow("SELECT owner_email FROM sessions").Scan(&email); err != nil || email != "" {
		t.Fatalf("old session owner_email = %q, %v; want empty", email, err)
	}
	if _, err := p.DownTo(ctx, 4); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.QueryRow("SELECT owner_email FROM sessions").Scan(&email); err == nil {
		t.Fatal("owner_email survived the down migration")
	}
}

// TestOpenWithoutMigrate: an Open that must not migrate refuses a fresh database, an older
// schema and a newer one, and leaves each as it found it; at the latest version it opens.
func TestOpenWithoutMigrate(t *testing.T) {
	ctx := context.Background()
	version := func(t *testing.T, cfg Config) (int64, error) {
		t.Helper()
		db, _, err := connect(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var v int64
		err = db.QueryRowContext(ctx, "SELECT MAX(version_id) FROM goose_db_version").Scan(&v)
		return v, err
	}

	fresh := testDB(t)
	if _, err := Open(ctx, fresh, WithoutMigrate()); core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "no CardOut schema") {
		t.Fatalf("fresh database: err = %v", err)
	}
	if fresh.Driver == "sqlite" {
		if _, err := os.Stat(fresh.DSN); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a refused open left a file at a missing path: %v", err)
		}
		if err := os.WriteFile(fresh.DSN, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(ctx, fresh, WithoutMigrate()); core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "no CardOut schema") {
			t.Fatalf("empty database file: err = %v", err)
		}
	}
	if _, err := version(t, fresh); err == nil {
		t.Fatal("a refused open created the version table")
	}

	cfg := testDB(t)
	s := openConfig(t, cfg)
	latest, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	src := s.migrations.ListSources()
	older := src[len(src)-2].Version
	if _, err := MigrateDownTo(ctx, cfg, older); err != nil {
		t.Fatal(err)
	}
	_, err = Open(ctx, cfg, WithoutMigrate())
	if core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), fmt.Sprintf("version %d", older)) || !strings.Contains(err.Error(), fmt.Sprint(latest)) {
		t.Fatalf("older schema: err = %v, want one naming %d and %d", err, older, latest)
	}
	if v, err := version(t, cfg); err != nil || v != older {
		t.Fatalf("schema after a refused open = %d, %v, want %d untouched", v, err, older)
	}

	s = openConfig(t, cfg)
	if _, err := s.db.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, true)"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(ctx, cfg, WithoutMigrate()); core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "newer") || !strings.Contains(err.Error(), "9999") {
		t.Fatalf("newer schema: err = %v", err)
	}
	if v, err := version(t, cfg); err != nil || v != 9999 {
		t.Fatalf("schema after a refused open = %d, %v, want 9999 untouched", v, err)
	}

	cur := testDB(t)
	openConfig(t, cur).Close()
	s = openConfig(t, cur, WithoutMigrate())
	if v, err := s.SchemaVersion(ctx); err != nil || v != latest {
		t.Fatalf("SchemaVersion without migrating = %d, %v, want %d", v, err, latest)
	}
	if _, err := s.ListRepos(ctx); err != nil {
		t.Fatalf("ListRepos without migrating: %v", err)
	}
}

// TestSchemaVersionOf: the schema version is read without migrating or creating anything, and a
// down-to that a failed blue/green switch runs keeps the rows written before it.
func TestSchemaVersionOf(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	if v, err := SchemaVersionOf(ctx, cfg); err != nil || v != 0 {
		t.Fatalf("no database: %d, %v, want 0", v, err)
	}
	if cfg.Driver == "sqlite" {
		if _, err := os.Stat(cfg.DSN); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("reading the version created %s: %v", cfg.DSN, err)
		}
	}

	s := openConfig(t, cfg)
	repo, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://example.invalid/rollback/kept", Name: "kept"})
	if err != nil {
		t.Fatal(err)
	}
	latest, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	src := s.migrations.ListSources()
	s.Close()
	if v, err := SchemaVersionOf(ctx, cfg); err != nil || v != latest {
		t.Fatalf("migrated database: %d, %v, want %d", v, err, latest)
	}

	older := src[len(src)-2].Version
	if _, err := MigrateDownTo(ctx, cfg, older); err != nil {
		t.Fatal(err)
	}
	if v, err := SchemaVersionOf(ctx, cfg); err != nil || v != older {
		t.Fatalf("after down-to: %d, %v, want %d", v, err, older)
	}
	s = openConfig(t, cfg)
	if _, err := s.RepoWorkspace(ctx, repo.Hash); err != nil {
		t.Fatalf("the repository written before the down-to is gone: %v", err)
	}
}
