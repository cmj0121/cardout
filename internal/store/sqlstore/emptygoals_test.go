package sqlstore

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

// emptyGoalsVersion is the migration that resets the empty goals not closed to initial.
const emptyGoalsVersion = 29

// emptyStory files a story with acceptance criteria and nothing beneath it.
func emptyStory(t *testing.T, s *SQL, parent *string) core.Card {
	t.Helper()
	return mustCreate(t, s, core.NewCard{Repo: repoA, Type: "story", Subject: "plan me", AC: []string{"tasks are filed"}, Parent: parent})
}

func TestEmptyGoalKeepsItsStoredStatus(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	g := emptyStory(t, s, nil)
	if g.Status != "initial" || g.Derived {
		t.Fatalf("fresh empty story = %s, derived %v", g.Status, g.Derived)
	}
	setStatus(t, s, g.Key, "blocked")
	c, _ := s.GetCard(ctx, g.Key)
	if c.Status != "blocked" || c.Derived {
		t.Fatalf("blocked empty story = %s, derived %v", c.Status, c.Derived)
	}
	list, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA, Type: []string{"epic", "story"}})
	for _, c := range list {
		if want := c.Key != g.Key; c.Derived != want {
			t.Fatalf("%s derived %v, want %v", c.Key, c.Derived, want)
		}
	}
	counts, _ := s.Counts(ctx, repoA)
	if counts["blocked"] != 1 {
		t.Fatalf("counts = %v, want the empty story blocked", counts)
	}
	// A goal whose cards are all closed is not empty: it still derives.
	setStatus(t, s, ka(7), "closed")
	if c, _ := s.GetCard(ctx, ka(6)); c.Status != "closed" || !c.Derived {
		t.Fatalf("story of closed cards = %s, derived %v", c.Status, c.Derived)
	}
}

func TestEmptyGoalPlanning(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	g := emptyStory(t, s, nil)

	_, err := s.PickCard(ctx, g.Key, nil, agentA)
	wantCode(t, err, core.Forbidden)
	queue(t, s, g.Key)
	if c, _ := s.GetCard(ctx, g.Key); c.Status != "queued" || last(c).Kind != "queue" {
		t.Fatalf("queued empty story = %s, last %+v", c.Status, last(c))
	}
	if _, err := s.UnqueueCard(ctx, g.Key, "", human); err != nil {
		t.Fatal(err)
	}
	if st := statusOf(t, s, g.Key); st != "initial" {
		t.Fatalf("unqueued empty story = %s", st)
	}
	queue(t, s, g.Key)

	claude := hold(t, s, g.Key, agentA)
	_, err = s.QueueCard(ctx, g.Key, "", human)
	wantCode(t, err, core.Forbidden)
	_, err = s.SetStatus(ctx, g.Key, "processing", "build it", claude)
	wantCode(t, err, core.Invalid)
	c, err := s.SetStatus(ctx, g.Key, "planning", "planning the tasks", claude)
	if err != nil || c.Status != "planning" || c.Pick == nil {
		t.Fatalf("empty story to planning = %+v, %v", c, err)
	}
	_, err = s.SetStatus(ctx, g.Key, "processing", "build it", claude)
	wantCode(t, err, core.Invalid)
	_, err = s.FailVerify(ctx, g.Key, "gap", claude)
	wantCode(t, err, core.Invalid)
	_, err = s.PassCard(ctx, g.Key, "done", claude)
	wantCode(t, err, core.Invalid)

	proposal := "```json\n[{\"type\":\"task\",\"subject\":\"do it\",\"ac\":[\"done\"]}]\n```"
	c, err = s.BlockCard(ctx, g.Key, proposal, "", claude)
	if err != nil || c.Status != "blocked" || c.Pick != nil || last(c).Kind != "block" {
		t.Fatalf("blocked empty story = %+v, %v", c, err)
	}
	_, err = s.PickCard(ctx, g.Key, nil, agentB)
	wantCode(t, err, core.Forbidden)
	_, err = s.Unblock(ctx, g.Key, "verifying", "verify", human)
	wantCode(t, err, core.Invalid)
	_, err = s.Unblock(ctx, g.Key, "merged", "accept", human)
	wantCode(t, err, core.Invalid)
	c, err = s.Unblock(ctx, g.Key, "queued", "file the two tasks we agreed", human)
	if err != nil || c.Status != "queued" || c.Pick != nil {
		t.Fatalf("unblocked empty story = %+v, %v", c, err)
	}
	status, q := c.Activity[len(c.Activity)-2], last(c)
	if status.Kind != "status" || status.From != "blocked" || status.To != "queued" ||
		q.Kind != "queue" || q.Actor.Kind != "human" || q.Actor.Name != human.Name {
		t.Fatalf("unblock to queued logged %+v then %+v, want a status then a human queue", status, q)
	}

	codex := hold(t, s, g.Key, agentB)
	if _, err := s.SetStatus(ctx, g.Key, "planning", "filing", codex); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTree(ctx, repoA, new(g.Key), core.NewTree{Type: "task", Subject: "do it", AC: []string{"done"}}, codex); err != nil {
		t.Fatal(err)
	}
	c, _ = s.GetCard(ctx, g.Key)
	if c.Status != "initial" || c.Pick != nil || !c.Derived {
		t.Fatalf("story after filing = %s, pick %+v, derived %v", c.Status, c.Pick, c.Derived)
	}
	if e := last(c); e.Kind != "edit" || !strings.HasPrefix(e.Text, "Planned: ") {
		t.Fatalf("story after filing logged %+v", e)
	}
	var stored string
	if err := s.db.QueryRow(s.q("SELECT status FROM cards WHERE key = ?"), g.Key).Scan(&stored); err != nil || stored != "initial" {
		t.Fatalf("stored status after filing = %q, %v", stored, err)
	}
	_, err = s.PickCard(ctx, g.Key, nil, agentA)
	wantCode(t, err, core.Forbidden)
}

func TestEmptyGoalUnblockToInitial(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	g := emptyStory(t, s, nil)
	setStatus(t, s, g.Key, "blocked")
	c, err := s.Unblock(ctx, g.Key, "initial", "later", human)
	if err != nil || c.Status != "initial" || last(c).Kind != "status" || last(c).To != "initial" {
		t.Fatalf("unblock to initial = %+v, %v", c, err)
	}
}

func TestFilingBeneathPlannedGoalByUpdate(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	g := emptyStory(t, s, nil)
	queue(t, s, g.Key)
	hold(t, s, g.Key, agentA)
	if _, err := s.UpdateCard(ctx, ka(8), core.CardPatch{SetParent: true, Parent: new(g.Key)}, human); err != nil {
		t.Fatal(err)
	}
	c, _ := s.GetCard(ctx, g.Key)
	if c.Status != "initial" || c.Pick != nil || !c.Derived {
		t.Fatalf("planned story after a card moved in = %s, pick %+v, derived %v", c.Status, c.Pick, c.Derived)
	}
}

func TestGoalLosingLastCardResets(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(6), "blocked")
	if _, err := s.UpdateCard(ctx, ka(7), core.CardPatch{SetParent: true, Parent: new(ka(2))}, human); err != nil {
		t.Fatal(err)
	}
	c, _ := s.GetCard(ctx, ka(6))
	if c.Status != "initial" || c.Derived || last(c).Kind != "edit" || !strings.Contains(last(c).Text, ka(7)) {
		t.Fatalf("story that lost its last card = %s, derived %v, last %+v", c.Status, c.Derived, last(c))
	}
	queue(t, s, ka(6))
	if st := statusOf(t, s, ka(6)); st != "queued" {
		t.Fatalf("emptied story queued = %s", st)
	}

	// Moving away one card of several, or the last card of a closed goal, changes nothing.
	n := len(mustGet(t, s, ka(2)).Activity)
	if _, err := s.UpdateCard(ctx, ka(7), core.CardPatch{SetParent: true, Parent: nil}, human); err != nil {
		t.Fatal(err)
	}
	if c := mustGet(t, s, ka(2)); len(c.Activity) != n || !c.Derived {
		t.Fatalf("story with cards left = %+v", c)
	}
	g := emptyStory(t, s, nil)
	task := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "t", Parent: new(g.Key)})
	setStatus(t, s, g.Key, "closed")
	if _, err := s.UpdateCard(ctx, task.Key, core.CardPatch{SetParent: true, Parent: nil}, human); err != nil {
		t.Fatal(err)
	}
	if c := mustGet(t, s, g.Key); c.Status != "closed" || last(c).Kind != "created" {
		t.Fatalf("closed story that lost its last card = %s, last %+v", c.Status, last(c))
	}
}

func TestGoalWithCardsPickedOnlyVerifying(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(6))
	queue(t, s, ka(7))
	if c := mustGet(t, s, ka(6)); c.Status != "queued" || !c.Derived {
		t.Fatalf("story of a queued task = %s, derived %v", c.Status, c.Derived)
	}
	_, err := s.PickCard(ctx, ka(6), nil, agentA)
	wantCode(t, err, core.Forbidden)
	setStatus(t, s, ka(7), "merged")
	if c := mustPick(t, s, ka(6), agentA); c.Status != "verifying" {
		t.Fatalf("picked story = %s", c.Status)
	}
}

func TestQueueEpicQueuesEmptyGoals(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	empty := emptyStory(t, s, new(ka(1)))
	inner := emptyStory(t, s, nil)
	legacyParent(t, s, inner.Key, ka(6))
	moved, err := s.QueueCard(ctx, ka(1), "", human)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{ka(3), ka(4), ka(5), ka(7), ka(8), empty.Key, inner.Key}
	if got := keys(moved); !slices.Equal(got, want) {
		t.Fatalf("queued = %v, want %v", got, want)
	}
	for _, k := range []string{empty.Key, inner.Key} {
		if c := mustGet(t, s, k); c.Status != "queued" || c.Derived || last(c).Kind != "queue" {
			t.Fatalf("%s = %s, derived %v, last %+v", k, c.Status, c.Derived, last(c))
		}
	}
	moved, err = s.UnqueueCard(ctx, ka(1), "", human)
	if err != nil || !slices.Contains(keys(moved), empty.Key) {
		t.Fatalf("unqueued = %v, %v", keys(moved), err)
	}
}

func TestMigrationResetsEmptyGoals(t *testing.T) {
	ctx := context.Background()
	db, p := goalsProvider(t)
	if _, err := p.UpTo(ctx, emptyGoalsVersion-1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO repos (hash, name, next_id) VALUES ('" + repoA + "', 'a', 20)"); err != nil {
		t.Fatal(err)
	}
	insert := func(id int, typ, status string, parent int) {
		t.Helper()
		var par any
		if parent > 0 {
			par = ka(parent)
		}
		q := "INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at, parent, pick_at, pick_agent, lease_at, passed_at) VALUES ($1, $2, $3, $4, $5, 's', $3, 'a', 'b', $6, 'p', 'claude', 'l', 'pa')"
		if backend != "postgres" {
			q = strings.NewReplacer("$1", "?1", "$2", "?2", "$3", "?3", "$4", "?4", "$5", "?5", "$6", "?6").Replace(q)
		}
		if _, err := db.Exec(q, ka(id), repoA, id, typ, status, par); err != nil {
			t.Fatal(err)
		}
	}
	insert(1, "epic", "merged", 0) // has story 2: untouched
	insert(2, "story", "blocked", 1)
	insert(3, "story", "merged", 0)
	insert(4, "story", "closed", 0)
	insert(5, "epic", "blocked", 0) // its card is closed: not empty
	insert(6, "task", "closed", 5)
	insert(7, "task", "queued", 0)
	if _, err := p.UpTo(ctx, emptyGoalsVersion); err != nil {
		t.Fatal(err)
	}
	const cols = "SELECT key, status, pick_agent, passed_at FROM cards ORDER BY id"
	want := []string{
		"[" + ka(1) + " merged claude pa]", "[" + ka(2) + " initial <nil> <nil>]", "[" + ka(3) + " initial <nil> <nil>]",
		"[" + ka(4) + " closed claude pa]", "[" + ka(5) + " blocked claude pa]", "[" + ka(6) + " closed claude pa]", "[" + ka(7) + " queued claude pa]",
	}
	if got := dumpRows(t, db, cols); !slices.Equal(got, want) {
		t.Fatalf("cards after up = %v, want %v", got, want)
	}
	if _, err := p.DownTo(ctx, emptyGoalsVersion-1); err != nil {
		t.Fatal(err)
	}
	if got := dumpRows(t, db, cols); !slices.Equal(got, want) {
		t.Fatalf("cards after down = %v, want %v", got, want)
	}
}

func TestTaskTurnedEmptyGoalResets(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	task := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "grows", AC: []string{"ok"}})
	queue(t, s, task.Key)
	claude := hold(t, s, task.Key, agentA)
	for _, to := range []string{"planning", "processing"} {
		if _, err := s.SetStatus(ctx, task.Key, to, "work", claude); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(s.q("UPDATE cards SET passed_at = 'pa' WHERE key = ?"), task.Key); err != nil {
		t.Fatal(err)
	}
	c, err := s.UpdateCard(ctx, task.Key, core.CardPatch{Type: new("story")}, human)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != "initial" || c.Pick != nil || c.PassedAt != nil || c.Derived || last(c).Kind != "edit" || !strings.HasPrefix(last(c).Text, "Now an empty goal") {
		t.Fatalf("task turned story = %s, pick %+v, passed %v, derived %v, last %+v", c.Status, c.Pick, c.PassedAt, c.Derived, last(c))
	}
	// A task with a card beneath it turned into a story derives its status: nothing is reset.
	parent := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "p"})
	child := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "c"})
	legacyParent(t, s, child.Key, parent.Key)
	setStatus(t, s, parent.Key, "queued")
	if _, err := s.UpdateCard(ctx, parent.Key, core.CardPatch{Type: new("story")}, human); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := s.db.QueryRow(s.q("SELECT status FROM cards WHERE key = ?"), parent.Key).Scan(&stored); err != nil || stored != "queued" {
		t.Fatalf("stored status of a task with a card turned story = %q, %v", stored, err)
	}
}

func TestImportResetsEmptyGoals(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	g := emptyStory(t, s, nil)
	setStatus(t, s, g.Key, "processing")
	const at = "2026-12-01T00:00:00.000Z"
	if _, err := s.db.Exec(s.q("UPDATE cards SET pick_at = ?, lease_at = ?, pick_agent = 'claude' WHERE key = ?"), at, at, g.Key); err != nil {
		t.Fatal(err)
	}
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
		if c := mustGet(t, dst, g.Key); c.Status != "initial" || c.Pick != nil {
			t.Fatalf("empty story imported from v%d = %s, pick %+v", version, c.Status, c.Pick)
		}
		if c := mustGet(t, dst, ka(6)); c.Status != "initial" || !c.Derived {
			t.Fatalf("story with a card imported from v%d = %s, derived %v", version, c.Status, c.Derived)
		}
	}
}

func mustGet(t *testing.T, s *SQL, key string) core.Card {
	t.Helper()
	c, err := s.GetCard(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
