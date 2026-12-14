package sqlstore

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

// markRoutine makes key a routine task, as a human would.
func markRoutine(t *testing.T, s *SQL, key string) core.Card {
	t.Helper()
	c, err := s.UpdateCard(context.Background(), key, core.CardPatch{Routine: new(true)}, human)
	if err != nil {
		t.Fatalf("mark %s routine: %v", key, err)
	}
	return c
}

func kinds(c core.Card) []string {
	out := make([]string, len(c.Activity))
	for i, e := range c.Activity {
		out[i] = e.Kind
	}
	return out
}

func TestRoutineOnlyOnTasks(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	for _, typ := range []string{"epic", "story", "bug"} {
		in := core.NewCard{Repo: repoA, Type: typ, Subject: "weekly", Routine: true}
		if typ == "story" {
			in.Parent = new(ka(1))
		}
		_, err := s.CreateCard(ctx, in, human)
		wantCode(t, err, core.Invalid)
	}
	_, err := s.CreateTree(ctx, repoA, new(ka(1)), core.NewTree{Type: "story", Subject: "s", Routine: true}, human)
	wantCode(t, err, core.Invalid)

	c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "weekly dependabot", Parent: new(ka(2)), Routine: true})
	if !c.Routine || c.Round != 0 || c.Activity[0].Text != "Created routine task" {
		t.Fatalf("created = %+v", c)
	}
	node, err := s.CreateTree(ctx, repoA, new(ka(2)), core.NewTree{Type: "task", Subject: "t", Routine: true}, human)
	if err != nil || !node.Card.Routine {
		t.Fatalf("CreateTree routine task = %+v, %v", node.Card, err)
	}

	_, err = s.UpdateCard(ctx, ka(5), core.CardPatch{Routine: new(true)}, human)
	wantCode(t, err, core.Invalid)
	c = markRoutine(t, s, ka(3))
	if !c.Routine || last(c).Kind != "edit" || last(c).Text != "Marked routine" {
		t.Fatalf("marked = %+v", c)
	}
	_, err = s.UpdateCard(ctx, ka(3), core.CardPatch{Type: new("bug")}, human)
	wantCode(t, err, core.Invalid)
	_, err = s.ConvertCard(ctx, ka(3), core.Convert{Type: "bug"}, human)
	wantCode(t, err, core.Invalid)
	_, err = s.ConvertCard(ctx, ka(2), core.Convert{Type: "epic", Mode: core.ModePromote}, human)
	wantCode(t, err, core.Invalid)
	if c, err = s.UpdateCard(ctx, ka(3), core.CardPatch{Routine: new(false)}, human); err != nil || c.Routine || last(c).Text != "Unmarked routine" {
		t.Fatalf("unmarked = %+v, %v", c, err)
	}
}

func TestRoutineMergeStartsOver(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	markRoutine(t, s, ka(3))
	base := "0123456789abcdef0123456789abcdef01234567"
	for round := 1; round <= 2; round++ {
		giveAC(t, s, ka(3))
		queue(t, s, ka(3))
		claude := hold(t, s, ka(3), agentA)
		if _, err := s.LinkCard(ctx, ka(3), new("chore/weekly"), new("https://github.com/cmj/cardout/pull/9"), claude); err != nil {
			t.Fatal(err)
		}
		setStatus(t, s, ka(3), "verifying")
		if _, err := s.db.Exec(s.q("UPDATE cards SET verify_failures = 1, review_rounds = 1, verify_base = ?, stacked_on = ? WHERE key = ?"),
			base, ka(4), ka(3)); err != nil {
			t.Fatal(err)
		}
		setStatus(t, s, ka(4), "merged")
		c, err := s.PassCard(ctx, ka(3), "ok", claude)
		if err != nil || c.Status != "verifying" || c.PassedAt == nil {
			t.Fatalf("round %d pass = %+v, %v", round, c, err)
		}
		res, err := s.MergeCheck(ctx, repoA, core.MergeScan{Landed: []core.Landing{{Key: ka(3), Base: &base}}, Checked: []string{ka(3)}}, core.System)
		if err != nil || !slices.Equal(res.Merged, []string{ka(3)}) {
			t.Fatalf("round %d merge = %+v, %v", round, res, err)
		}
		c, err = s.GetCard(ctx, ka(3))
		if err != nil {
			t.Fatal(err)
		}
		if c.Status != "initial" || !c.Routine || c.Round != round || c.Branch != nil || c.PR != nil || c.PassedAt != nil ||
			c.ReviewRounds != 0 || c.VerifyFailures != 0 || c.MergeChecks != 0 || c.MergeDueAt != nil || c.VerifyBase != nil ||
			c.StackedOn != nil || c.Pick != nil {
			t.Fatalf("round %d: card = %+v", round, c)
		}
		merge, reinit := c.Activity[len(c.Activity)-2], last(c)
		if merge.Kind != "merge" || merge.To != "merged" || reinit.Kind != "reinit" || reinit.From != "merged" || reinit.To != "initial" ||
			!strings.Contains(reinit.Text, "round") {
			t.Fatalf("round %d events = %+v, %+v", round, merge, reinit)
		}
		if n := strings.Count(strings.Join(kinds(c), " "), "reinit"); n != round {
			t.Fatalf("round %d: %d reinit events", round, n)
		}
	}
}

func TestRoutineRoundOnlyFromStarted(t *testing.T) {
	s := fixture(t)
	markRoutine(t, s, ka(3))
	res, err := s.MergeReport(context.Background(), repoA, []string{ka(3)}, nil, agentA)
	if err != nil || !slices.Equal(res.Skipped, []string{ka(3)}) {
		t.Fatalf("merge report on an initial routine = %+v, %v", res, err)
	}
}

func TestRoutinePassWithoutBranchStartsOver(t *testing.T) {
	s := fixture(t)
	markRoutine(t, s, ka(3))
	c := passed(t, s, ka(3))
	if c.Status != "initial" || c.Round != 1 || c.PassedAt != nil || c.MergeDueAt != nil || c.Pick != nil {
		t.Fatalf("pass without branch = %+v", c)
	}
	pass, reinit := c.Activity[len(c.Activity)-2], last(c)
	if pass.Kind != "pass" || reinit.Kind != "reinit" || reinit.From != "verifying" || reinit.To != "initial" {
		t.Fatalf("events = %+v, %+v", pass, reinit)
	}

	// A routine task with a branch waits for its merge check like any other.
	markRoutine(t, s, ka(4))
	giveAC(t, s, ka(4))
	queue(t, s, ka(4))
	claude := hold(t, s, ka(4), agentA)
	if _, err := s.LinkCard(context.Background(), ka(4), new("chore/weekly"), nil, claude); err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, ka(4), "verifying")
	c, err := s.PassCard(context.Background(), ka(4), "ok", claude)
	if err != nil || c.Status != "verifying" || c.PassedAt == nil || c.Round != 0 {
		t.Fatalf("pass with branch = %+v, %v", c, err)
	}
}

func TestRoutineCannotBeDependedOn(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	markRoutine(t, s, ka(3))
	_, err := s.UpdateCard(ctx, ka(4), core.CardPatch{DependsOn: &[]string{ka(3)}}, human)
	wantCode(t, err, core.Invalid)
	_, err = s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "t", Parent: new(ka(2)), DependsOn: []string{ka(3)}}, human)
	wantCode(t, err, core.Invalid)
	_, err = s.CreateTree(ctx, repoA, new(ka(2)), core.NewTree{Type: "task", Subject: "t", DependsOn: []string{ka(3)}}, human)
	wantCode(t, err, core.Invalid)
	giveAC(t, s, ka(4))
	queue(t, s, ka(4))
	claude := hold(t, s, ka(4), agentA)
	_, err = s.DependCard(ctx, ka(4), []string{ka(3)}, claude)
	wantCode(t, err, core.Invalid)

	// A card others depend on cannot become routine.
	if _, err := s.UpdateCard(ctx, ka(7), core.CardPatch{DependsOn: &[]string{ka(5)}}, human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateCard(ctx, ka(5), core.CardPatch{Type: new("task")}, human); err != nil {
		t.Fatal(err)
	}
	_, err = s.UpdateCard(ctx, ka(5), core.CardPatch{Routine: new(true)}, human)
	wantCode(t, err, core.Invalid)
}

func TestRoutineCannotBeStackedOn(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	markRoutine(t, s, ka(3))
	giveAC(t, s, ka(4))
	queue(t, s, ka(4))
	claude := hold(t, s, ka(4), agentA)
	_, err := s.StackCard(ctx, ka(4), new(ka(3)), claude)
	wantCode(t, err, core.Invalid)

	// A card others are stacked on cannot become routine.
	if _, err := s.StackCard(ctx, ka(4), new(ka(5)), claude); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateCard(ctx, ka(5), core.CardPatch{Type: new("task")}, human); err != nil {
		t.Fatal(err)
	}
	_, err = s.UpdateCard(ctx, ka(5), core.CardPatch{Routine: new(true)}, human)
	wantCode(t, err, core.Invalid)
}

func TestRoutineParentStatus(t *testing.T) {
	cases := []struct {
		name         string
		set          map[int]string // story 2's cards; 3 is the routine task
		story, epic  string
		closeOthers  bool // story 6 and task 8 have ended, so the epic follows story 2
		storyDerived bool
	}{
		{name: "between rounds, rest done", set: map[int]string{3: "initial", 4: "merged", 5: "closed"}, story: "initial", epic: "initial", closeOthers: true},
		{name: "between rounds, rest closed", set: map[int]string{3: "initial", 4: "closed", 5: "closed"}, story: "initial", epic: "initial", closeOthers: true},
		{name: "round running", set: map[int]string{3: "queued", 4: "merged", 5: "closed"}, story: "queued", epic: "queued", closeOthers: true},
		{name: "round verifying", set: map[int]string{3: "verifying", 4: "merged", 5: "merged"}, story: "queued", epic: "queued", closeOthers: true},
		{name: "between rounds, other work open", set: map[int]string{3: "initial", 4: "processing", 5: "merged"}, story: "queued", epic: "queued", closeOthers: true},
		{name: "between rounds, epic has other work", set: map[int]string{3: "initial", 4: "merged", 5: "merged"}, story: "initial", epic: "queued"},
		{name: "routine closed", set: map[int]string{3: "closed", 4: "merged", 5: "closed"}, story: "verifying", epic: "queued", closeOthers: true},
		{name: "all closed", set: map[int]string{3: "closed", 4: "closed", 5: "closed"}, story: "closed", epic: "closed", closeOthers: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			markRoutine(t, s, ka(3))
			for id, st := range tc.set {
				setStatus(t, s, ka(id), st)
			}
			if tc.closeOthers {
				setStatus(t, s, ka(7), "closed")
				setStatus(t, s, ka(8), "closed")
			} else {
				setStatus(t, s, ka(7), "merged")
				setStatus(t, s, ka(8), "processing")
			}
			if got := getCard(t, s, ka(2)).Status; got != tc.story {
				t.Fatalf("story = %s, want %s", got, tc.story)
			}
			if got := getCard(t, s, ka(1)).Status; got != tc.epic {
				t.Fatalf("epic = %s, want %s", got, tc.epic)
			}
		})
	}
}

func TestRoutineBoardRoundTrip(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	markRoutine(t, s, ka(3))
	passed(t, s, ka(3))
	board, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst := open(t)
	if _, err := dst.ImportBoard(ctx, board, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	c, err := dst.GetCard(ctx, ka(3))
	if err != nil || !c.Routine || c.Round != 1 {
		t.Fatalf("imported = %+v, %v", c, err)
	}
	for _, r := range board.Repositories {
		for i := range r.Cards {
			if r.Cards[i].Key == ka(5) {
				r.Cards[i].Routine = true
			}
		}
	}
	_, err = open(t).ImportBoard(ctx, board, core.OnConflictRefuse)
	wantCode(t, err, core.Invalid)
}
