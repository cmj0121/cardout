package sqlstore

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

// TestListsLoadNoActivity: every method that returns a list or tree leaves each card's activity
// unloaded (nil, no JSON key); every method that returns one card loads it.
func TestListsLoadNoActivity(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	light := func(what string, cards []core.Card, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if len(cards) == 0 {
			t.Fatalf("%s returned no card", what)
		}
		for _, c := range cards {
			if c.Activity != nil {
				t.Errorf("%s: %s carries %d events", what, c.Key, len(c.Activity))
			}
		}
	}
	full := func(what string, c core.Card, err error) core.Card {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if len(c.Activity) == 0 {
			t.Errorf("%s: %s has no activity", what, c.Key)
		}
		return c
	}
	var flat func(core.Node) []core.Card
	flat = func(n core.Node) []core.Card {
		out := []core.Card{n.Card}
		for _, child := range n.Children {
			out = append(out, flat(child)...)
		}
		return out
	}

	c, err := s.GetCard(ctx, ka(3))
	full("GetCard", c, err)
	c, err = s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "task 9", Parent: new(ka(6))}, human)
	full("CreateCard", c, err)
	ac := []string{"works"}
	for _, what := range []string{"UpdateCard", "UpdateCard unchanged"} {
		c, err = s.UpdateCard(ctx, ka(3), core.CardPatch{AC: &ac}, human)
		full(what, c, err)
	}
	c, err = s.Comment(ctx, ka(3), "note", human)
	full("Comment", c, err)

	cards, err := s.QueueCard(ctx, ka(3), "", human)
	light("QueueCard", cards, err)
	cards, err = s.UnqueueCard(ctx, ka(3), "", human)
	light("UnqueueCard", cards, err)
	queue(t, s, ka(3))

	c, err = s.PickCard(ctx, ka(3), nil, agentA)
	claude := agentA
	claude.Token = full("PickCard", c, err).PickToken
	c, err = s.RenewCard(ctx, ka(3), claude)
	full("RenewCard", c, err)
	c, err = s.LinkCard(ctx, ka(3), new("feat/x"), nil, claude)
	full("LinkCard", c, err)
	for _, to := range []string{"planning", "processing", "verifying"} {
		c, err = s.SetStatus(ctx, ka(3), to, "on it", claude)
		full("SetStatus "+to, c, err)
	}
	c, err = s.FailVerify(ctx, ka(3), "red", claude)
	full("FailVerify", c, err)
	setStatus(t, s, ka(3), "verifying")
	c, err = s.RequestChanges(ctx, ka(3), "rename it", claude)
	full("RequestChanges", c, err)
	setStatus(t, s, ka(3), "verifying")
	c, err = s.PassCard(ctx, ka(3), "ok", claude)
	full("PassCard", c, err)
	due, _, err := s.MergeDue(ctx, repoA)
	light("MergeDue", due, err)
	c, err = s.ReleaseCard(ctx, ka(3), "", claude)
	full("ReleaseCard", c, err)

	queue(t, s, ka(4))
	c, err = s.PickCard(ctx, ka(4), nil, agentA)
	full("PickCard without AC", c, err)
	if c.Status != "blocked" {
		t.Fatalf("picked without AC = %s, want blocked", c.Status)
	}
	c, err = s.Unblock(ctx, ka(4), "queued", "go on", human)
	full("Unblock", c, err)
	giveAC(t, s, ka(4))
	c, err = s.BlockCard(ctx, ka(4), "stuck", core.BlockQuestion, hold(t, s, ka(4), agentA))
	full("BlockCard", c, err)

	for _, what := range []string{"StackCard", "StackCard unchanged"} {
		c, err = s.StackCard(ctx, ka(5), new(ka(4)), human)
		full(what, c, err)
	}
	for _, what := range []string{"DependCard", "DependCard unchanged"} {
		c, err = s.DependCard(ctx, ka(7), []string{ka(8)}, human)
		full(what, c, err)
	}

	cards, err = s.ListCards(ctx, core.CardFilter{Repo: repoA})
	light("ListCards", cards, err)
	page, err := s.ListCardsPage(ctx, core.CardFilter{Repo: repoA}, 3, "")
	light("ListCardsPage", page.Cards, err)
	cards, err = s.Ancestors(ctx, ka(3))
	light("Ancestors", cards, err)
	n, err := s.Tree(ctx, ka(1))
	light("Tree", flat(n), err)
	moved, err := s.MoveCard(ctx, ka(7), core.Target{After: ka(8)}, human)
	light("MoveCard", moved.Cards, err)
	n, err = s.CreateTree(ctx, repoA, nil, core.NewTree{Type: "story", Subject: "s", Children: []core.NewTree{{Type: "task", Subject: "t"}}}, human)
	light("CreateTree", flat(n), err)
	nodes, err := s.FileTrees(ctx, repoA, nil, []core.NewTree{{Type: "task", Subject: "filed"}}, true, human)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("FileTrees = %+v, %v", nodes, err)
	}
	light("FileTrees", flat(nodes[0]), nil)
	imported, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(3, "task", "first")}, human)
	light("ImportIssues", imported.Imported, err)

	closed, err := s.CloseCard(ctx, ka(8), "not needed", human)
	full("CloseCard", closed.Card, err)
	closed, err = s.CloseLanded(ctx, ka(7), "landed by hand", human)
	full("CloseLanded", closed.Card, err)
	setStatus(t, s, ka(3), "merged")
	cards, err = s.CloseMerged(ctx, repoA, "tidy", human)
	light("CloseMerged", cards, err)

	listed, err := json.Marshal(cards[0])
	if err != nil || strings.Contains(string(listed), `"activity"`) {
		t.Fatalf("listed card JSON has an activity key: %s, %v", listed, err)
	}
	if _, err := s.db.Exec(s.q("DELETE FROM activity WHERE card = ?"), ka(5)); err != nil {
		t.Fatal(err)
	}
	c, err = s.GetCard(ctx, ka(5))
	if err != nil || c.Activity == nil {
		t.Fatalf("a card without events: activity %v, %v; want loaded and empty", c.Activity, err)
	}
	if one, err := json.Marshal(c); err != nil || !strings.Contains(string(one), `"activity":[]`) {
		t.Fatalf("one card's JSON = %s, %v; want an empty activity", one, err)
	}
}

// summaryBoard files five tasks in repo A and leaves them: 1 blocked by its holder after a human
// queued it, 2 queued by an agent then unqueued, 3 blocked then unblocked, 4 blocked at the
// review-round limit, 5 never queued.
func summaryBoard(t *testing.T, s *SQL) {
	t.Helper()
	ctx := context.Background()
	addRepo(t, s, repoA, "cmj/cardout")
	for range 5 {
		mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "task", AC: []string{"works"}})
	}
	if _, _, err := s.SyncRules(ctx, repoA, []byte("version: 1\nblocked:\n  max_review_rounds: 1\n"), core.SourceAgent, agentA); err != nil {
		t.Fatal(err)
	}
	block := func(key, text string) {
		t.Helper()
		queue(t, s, key)
		if _, err := s.BlockCard(ctx, key, text, core.BlockQuestion, hold(t, s, key, agentA)); err != nil {
			t.Fatal(err)
		}
	}
	block(ka(1), "first try")
	if _, err := s.Unblock(ctx, ka(1), "queued", "try again", human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BlockCard(ctx, ka(1), "need **input**", core.BlockQuestion, hold(t, s, ka(1), agentA)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.QueueCard(ctx, ka(2), "", agentA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UnqueueCard(ctx, ka(2), "", human); err != nil {
		t.Fatal(err)
	}
	block(ka(3), "stuck")
	if _, err := s.Unblock(ctx, ka(3), "queued", "go on", human); err != nil {
		t.Fatal(err)
	}
	queue(t, s, ka(4))
	claude := hold(t, s, ka(4), agentA)
	setStatus(t, s, ka(4), "verifying")
	if _, err := s.RequestChanges(ctx, ka(4), "rename the flag", claude); err != nil {
		t.Fatal(err)
	}
}

// wantSummaries checks every card of repo A, listed and read alone, carries the LastQueue and
// LastBlock its activity gives, and returns them as JSON by key.
func wantSummaries(t *testing.T, s *SQL) map[string]string {
	t.Helper()
	ctx := context.Background()
	cards, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, c := range cards {
		one := full(t, s, c)
		var queued, blocked *core.EventRef
		for _, e := range one.Activity {
			ref := &core.EventRef{At: e.At, Actor: core.Actor{Kind: e.Actor.Kind, Name: e.Actor.Name}}
			if e.Kind == "queue" {
				queued = ref
			}
			if e.To == "blocked" && one.Status == "blocked" {
				ref.Text = e.Text
				blocked = ref
			}
		}
		for what, got := range map[string]core.Card{"listed": c, "one": one} {
			if !reflect.DeepEqual(got.LastQueue, queued) || !reflect.DeepEqual(got.LastBlock, blocked) {
				t.Errorf("%s %s: lastQueue %+v, lastBlock %+v; activity gives %+v, %+v", what, c.Key, got.LastQueue, got.LastBlock, queued, blocked)
			}
		}
		raw, err := json.Marshal(struct{ Queue, Block *core.EventRef }{c.LastQueue, c.LastBlock})
		if err != nil {
			t.Fatal(err)
		}
		out[c.Key] = string(raw)
	}
	return out
}

func TestEventSummary(t *testing.T) {
	s := open(t)
	summaryBoard(t, s)
	wantSummaries(t, s)
	cards, err := s.ListCards(context.Background(), core.CardFilter{Repo: repoA})
	if err != nil || len(cards) != 5 {
		t.Fatalf("cards = %v, %v", keys(cards), err)
	}
	agent := core.Actor{Kind: "agent", Name: agentA.Name}
	if c := cards[0]; c.LastBlock == nil || c.LastBlock.Text != "need **input**" || c.LastBlock.Actor != agent ||
		c.LastQueue == nil || c.LastQueue.Actor != human || c.LastQueue.Text != "" {
		t.Errorf("blocked card: lastBlock %+v, lastQueue %+v", c.LastBlock, c.LastQueue)
	}
	if c := cards[1]; c.Status != "initial" || c.LastQueue == nil || c.LastQueue.Actor != agent || c.LastBlock != nil {
		t.Errorf("unqueued card: %s, lastQueue %+v, lastBlock %+v", c.Status, c.LastQueue, c.LastBlock)
	}
	if c := cards[2]; c.Status != "queued" || c.LastBlock != nil || c.BlockCause != nil {
		t.Errorf("unblocked card: %s, lastBlock %+v", c.Status, c.LastBlock)
	}
	if c := cards[3]; c.LastBlock == nil || c.LastBlock.Text != "rename the flag" {
		t.Errorf("review-limit card: lastBlock %+v, want the reviewer's comment", c.LastBlock)
	}
	if c := cards[4]; c.LastQueue != nil || c.LastBlock != nil {
		t.Errorf("never queued card: lastQueue %+v, lastBlock %+v", c.LastQueue, c.LastBlock)
	}
	raw, err := json.Marshal(cards[4])
	if err != nil || strings.Contains(string(raw), "lastQueue") || strings.Contains(string(raw), "lastBlock") {
		t.Errorf("never queued card JSON = %s, %v", raw, err)
	}
}

// TestMigrationEventSummary: migration 38 backfills from the activity what logEvent writes.
func TestMigrationEventSummary(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg)
	summaryBoard(t, s)
	want := wantSummaries(t, s)
	s.Close()

	if v, err := MigrateDownTo(ctx, cfg, 37); err != nil || v != 37 {
		t.Fatalf("MigrateDownTo = %d, %v", v, err)
	}
	db, _, err := connect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"queue_at", "queue_actor_kind", "queue_actor_name", "block_at", "block_actor_kind", "block_actor_name", "block_text"} {
		if _, err := db.Exec("SELECT " + col + " FROM cards"); err == nil {
			t.Errorf("%s survived the down migration", col)
		}
	}
	db.Close()

	s = openConfig(t, cfg)
	if got := wantSummaries(t, s); !reflect.DeepEqual(got, want) {
		t.Fatalf("after down and up:\n got %v\nwant %v", got, want)
	}
}

// TestImportBoardEventSummary: an imported board's cards carry the summaries of the board it
// was exported from.
func TestImportBoardEventSummary(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	summaryBoard(t, s)
	want := wantSummaries(t, s)
	board, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst := openConfig(t, testDB(t))
	if _, err := dst.ImportBoard(ctx, board, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	if got := wantSummaries(t, dst); !reflect.DeepEqual(got, want) {
		t.Fatalf("imported:\n got %v\nwant %v", got, want)
	}
}
