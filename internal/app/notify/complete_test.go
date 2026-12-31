package notify

import (
	"cmp"
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// The cards of a seeded board, by the id each gets in apptest.RepoA.
const (
	epic     = 1 // holds story and spare
	story    = 2 // holds task, waiter and stacked
	task     = 3 // the card the rows work
	waiter   = 4 // depends on task
	stacked  = 5 // a bug stacked on task
	spare    = 6 // an empty story beneath epic
	loose    = 7 // top-level tasks
	loose2   = 8
	loose3   = 9
	lonely   = 10 // a top-level empty story
	nextCard = 11 // the id the next card filed gets
)

// seeded is a store that publishes on b, holding a board with parents, children, a dependency
// and a stacked card.
type seeded struct {
	t   *testing.T
	ctx context.Context
	st  store.Store
	b   *Broker
}

func k(id int) string { return apptest.KeyA(id) }

// newSeeded files the board on a store whose clock moves a millisecond each time it is read,
// so no two writes share a time and every write shows in updatedAt.
func newSeeded(t *testing.T) *seeded {
	t.Helper()
	var ticks atomic.Int64
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return start.Add(time.Duration(ticks.Add(1)) * time.Millisecond) }
	b := NewBroker(zerolog.Nop(), DefaultCaps)
	raw := apptest.OpenStoreAt(t, filepath.Join(t.TempDir(), "cardout.db"), sqlstore.WithClock(clock))
	e := &seeded{t: t, ctx: context.Background(), st: Wrap(raw, b, nil), b: b}
	for _, url := range []string{apptest.RepoURL, "https://github.com/cmj/other"} {
		if _, err := e.st.CreateRepo(e.ctx, core.NewRepo{URL: url}); err != nil {
			t.Fatal(err)
		}
	}
	ac := []string{"done"}
	for _, in := range []core.NewCard{
		{Type: "epic", Subject: "epic", AC: ac},
		{Type: "story", Subject: "story", AC: ac, Parent: new(k(epic))},
		{Type: "task", Subject: "task", AC: ac, Parent: new(k(story))},
		{Type: "task", Subject: "waiter", AC: ac, Parent: new(k(story)), DependsOn: []string{k(task)}},
		{Type: "bug", Subject: "stacked", AC: ac, Parent: new(k(story))},
		{Type: "story", Subject: "spare", AC: ac, Parent: new(k(epic))},
		{Type: "task", Subject: "loose", AC: ac},
		{Type: "task", Subject: "loose two", AC: ac},
		{Type: "task", Subject: "loose three", AC: ac},
		{Type: "story", Subject: "lonely", AC: ac},
	} {
		in.Repo = apptest.RepoA
		if _, err := e.st.CreateCard(e.ctx, in, apptest.Ada); err != nil {
			t.Fatal(err)
		}
	}
	e.must(e.st.StackCard(e.ctx, k(stacked), new(k(task)), apptest.Ada))
	if _, err := e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoB, Type: "task", Subject: "elsewhere"}, apptest.Ada); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *seeded) must(_ core.Card, err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

// The stages work takes a card through, in order.
var stages = []string{"queued", "picked", "planning", "processing", "verifying", "passed"}

// work takes the task or bug id from initial to the stage to and returns its holder, the agent
// with the pick token.
func (e *seeded) work(id int, to string) core.Actor {
	e.t.Helper()
	by := apptest.Worker
	for _, stage := range stages {
		var err error
		switch stage {
		case "queued":
			_, err = e.st.QueueCard(e.ctx, k(id), "", apptest.Ada)
		case "picked":
			var c core.Card
			c, err = e.st.PickCard(e.ctx, k(id), nil, by)
			by.Token = c.PickToken
		case "passed":
			_, err = e.st.PassCard(e.ctx, k(id), "green", by)
		default:
			_, err = e.st.SetStatus(e.ctx, k(id), stage, "to "+stage, by)
		}
		if err != nil {
			e.t.Fatalf("%s to %s: %v", k(id), stage, err)
		}
		if stage == to {
			return by
		}
	}
	e.t.Fatalf("no stage %s", to)
	return by
}

func (e *seeded) list(touched ...string) []core.Card {
	e.t.Helper()
	cards, err := e.st.ListCards(e.ctx, core.CardFilter{Repo: apptest.RepoA, Touched: touched})
	if err != nil {
		e.t.Fatal(err)
	}
	return cards
}

// patched is board as a client holding it shows it after reading keys again: every card of got
// put in by key, every key of keys that got lacks taken out, in rank order.
func patched(board []core.Card, keys []string, got []core.Card) []core.Card {
	at := map[string]core.Card{}
	for _, c := range board {
		at[c.Key] = c
	}
	for _, key := range keys {
		delete(at, key)
	}
	for _, c := range got {
		at[c.Key] = c
	}
	out := make([]core.Card, 0, len(at))
	for _, c := range at {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b core.Card) int { return cmp.Or(cmp.Compare(a.Rank, b.Rank), cmp.Compare(a.ID, b.ID)) })
	return out
}

// differing names the cards two lists of a board disagree on.
func differing(a, b []core.Card) []string {
	at := map[string]core.Card{}
	for _, c := range a {
		at[c.Key] = c
	}
	var out []string
	for _, c := range b {
		if was, ok := at[c.Key]; !ok || !reflect.DeepEqual(was, c) {
			out = append(out, c.Key)
		}
		delete(at, c.Key)
	}
	for key := range at {
		out = append(out, key)
	}
	slices.Sort(out)
	return out
}

// What a write must publish.
const (
	complete  = iota // complete changes whose cards, read again and patched in, give the full list
	unflagged        // changes without the flag
	stale            // unflagged, and patching in the cards of each change would not give the full list
	resync           // one resync
)

// write is one row: a write to a seeded board, after prep, and what it must publish. prep
// returns the actor the write is made as.
type write struct {
	name string
	prep func(e *seeded) core.Actor
	run  func(e *seeded, by core.Actor) error
	want int
}

func one(_ core.Card, err error) error      { return err }
func many(_ []core.Card, err error) error   { return err }
func closed(_ core.Closed, err error) error { return err }

// worked preps a row by taking task to a stage.
func worked(to string) func(*seeded) core.Actor {
	return func(e *seeded) core.Actor { return e.work(task, to) }
}

var issue4 = core.Issue{Number: 4, URL: "https://github.com/cmj/cardout/issues/4"}

// waits preps a row with a card filed last that waits for its GitHub issue.
func waits(e *seeded) core.Actor {
	e.t.Helper()
	if _, _, err := e.st.SyncRules(e.ctx, apptest.RepoA, []byte("version: 1\ngithub:\n  issue_sync: all\n"), core.SourceRemote, core.System); err != nil {
		e.t.Fatal(err)
	}
	e.must(e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "task", Subject: "waiting"}, apptest.Ada))
	return apptest.Ada
}

var writes = []write{
	{name: "CreateCard", run: func(e *seeded, by core.Actor) error {
		return one(e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "task", Subject: "new", Parent: new(k(story)), DependsOn: []string{k(task)}}, by))
	}},
	{name: "CreateCard at the top", run: func(e *seeded, by core.Actor) error {
		return one(e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "bug", Subject: "first", Place: "top"}, by))
	}},
	{name: "CreateCard beneath a queued empty goal, which it plans",
		prep: func(e *seeded) core.Actor { return e.work(spare, "queued") },
		run: func(e *seeded, by core.Actor) error {
			return one(e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "task", Subject: "new", Parent: new(k(spare))}, apptest.Ada))
		}},
	{name: "CreateTree", run: func(e *seeded, by core.Actor) error {
		_, err := e.st.CreateTree(e.ctx, apptest.RepoA, new(k(epic)), core.NewTree{Type: "story", Subject: "s", Children: []core.NewTree{
			{Type: "task", Subject: "a", Ref: "a"}, {Type: "task", Subject: "b", DependsOn: []string{"a", k(task)}}}}, by)
		return err
	}},
	{name: "FileTrees queued", run: func(e *seeded, by core.Actor) error {
		_, err := e.st.FileTrees(e.ctx, apptest.RepoA, new(k(lonely)), []core.NewTree{{Type: "task", Subject: "a"}, {Type: "bug", Subject: "b"}}, true, by)
		return err
	}},
	{name: "ImportIssues", run: func(e *seeded, by core.Actor) error {
		_, err := e.st.ImportIssues(e.ctx, apptest.RepoA, []core.NewIssue{
			{Issue: core.Issue{Number: 4, URL: "https://github.com/cmj/cardout/issues/4"}, Type: "bug", Subject: "four"},
			{Issue: core.Issue{Number: 5, URL: "https://github.com/cmj/cardout/issues/5"}, Type: "task", Subject: "five"}}, by)
		return err
	}},
	{name: "ImportIssues, which links the card waiting for one", prep: waits, run: func(e *seeded, by core.Actor) error {
		due, err := e.st.IssueCreateDue(e.ctx, "", 1, 1)
		if err != nil {
			return err
		}
		_, err = e.st.ImportIssues(e.ctx, apptest.RepoA, []core.NewIssue{{Issue: issue4, Type: "task", Subject: "four",
			MarkerKey: due[0].Key, MarkerNonce: due[0].Nonce, CreatedAt: time.Now()}}, by)
		return err
	}},
	{name: "IssueCreated", want: unflagged, prep: waits, run: func(e *seeded, by core.Actor) error {
		return e.st.IssueCreated(e.ctx, k(lonely+1), issue4)
	}},
	{name: "IssueCreated for a number another card holds", want: unflagged,
		prep: func(e *seeded) core.Actor {
			if _, err := e.st.ImportIssues(e.ctx, apptest.RepoA, []core.NewIssue{{Issue: issue4, Type: "task", Subject: "four"}}, apptest.Ada); err != nil {
				e.t.Fatal(err)
			}
			return waits(e)
		},
		run: func(e *seeded, by core.Actor) error {
			if err := e.st.IssueCreated(e.ctx, k(lonely+2), issue4); core.CodeOf(err) != core.Conflict {
				e.t.Errorf("IssueCreated = %v, want conflict", err)
			}
			return nil
		}},
	{name: "IssueCreateFailed", want: unflagged, prep: waits, run: func(e *seeded, by core.Actor) error {
		return e.st.IssueCreateFailed(e.ctx, k(lonely+1), "no answer", time.Now(), true)
	}},
	{name: "Comment", run: func(e *seeded, by core.Actor) error { return one(e.st.Comment(e.ctx, k(task), "a note", by)) }},
	{name: "Reply", run: func(e *seeded, by core.Actor) error {
		return one(e.st.Reply(e.ctx, k(task), "an answer", apptest.Worker))
	}},
	{name: "EditCard, once previewed", run: func(e *seeded, by core.Actor) error {
		edit, err := e.st.PreviewEdit(e.ctx, k(story), core.TextPatch{Subject: new("renamed")})
		if err != nil {
			return err
		}
		return one(e.st.EditCard(e.ctx, k(story), edit, apptest.Worker))
	}},
	{name: "UpdateCard text", run: func(e *seeded, by core.Actor) error {
		return one(e.st.UpdateCard(e.ctx, k(task), core.CardPatch{Subject: new("renamed"), AC: &[]string{"a", "b"}}, by))
	}},
	{name: "UpdateCard dependencies and stack", run: func(e *seeded, by core.Actor) error {
		return one(e.st.UpdateCard(e.ctx, k(waiter), core.CardPatch{DependsOn: &[]string{k(loose)}, SetStackedOn: true, StackedOn: new(k(loose2))}, by))
	}},
	{name: "UpdateCard routine, which idles the goals above", run: func(e *seeded, by core.Actor) error {
		return one(e.st.UpdateCard(e.ctx, k(loose), core.CardPatch{Routine: new(true)}, by))
	}},
	{name: "MoveCard", run: func(e *seeded, by core.Actor) error {
		_, err := e.st.MoveCard(e.ctx, k(loose3), core.Target{Before: k(task)}, by)
		return err
	}},
	{name: "QueueCard", run: func(e *seeded, by core.Actor) error { return many(e.st.QueueCard(e.ctx, k(task), "", by)) }},
	{name: "QueueCard an empty goal", run: func(e *seeded, by core.Actor) error { return many(e.st.QueueCard(e.ctx, k(spare), "", by)) }},
	{name: "UnqueueCard", prep: worked("queued"), run: func(e *seeded, by core.Actor) error {
		return many(e.st.UnqueueCard(e.ctx, k(task), "", apptest.Ada))
	}},
	{name: "PickCard", prep: worked("queued"), run: func(e *seeded, by core.Actor) error {
		return one(e.st.PickCard(e.ctx, k(task), nil, apptest.Worker))
	}},
	{name: "PickCard without acceptance criteria, which blocks it",
		prep: func(e *seeded) core.Actor {
			e.must(e.st.UpdateCard(e.ctx, k(task), core.CardPatch{AC: &[]string{}}, apptest.Ada))
			return e.work(task, "queued")
		},
		run: func(e *seeded, by core.Actor) error { return one(e.st.PickCard(e.ctx, k(task), nil, apptest.Worker)) }},
	{name: "ReleaseCard", prep: worked("picked"), run: func(e *seeded, by core.Actor) error { return one(e.st.ReleaseCard(e.ctx, k(task), "", by)) }},
	{name: "RenewCard", prep: worked("picked"), run: func(e *seeded, by core.Actor) error { return one(e.st.RenewCard(e.ctx, k(task), by)) }},
	{name: "SetStatus, which the goals above derive from", prep: worked("picked"), run: func(e *seeded, by core.Actor) error {
		return one(e.st.SetStatus(e.ctx, k(task), "planning", "plan", by))
	}},
	{name: "FailVerify", prep: worked("verifying"), run: func(e *seeded, by core.Actor) error { return one(e.st.FailVerify(e.ctx, k(task), "red", by)) }},
	{name: "RequestChanges", prep: worked("verifying"), run: func(e *seeded, by core.Actor) error {
		return one(e.st.RequestChanges(e.ctx, k(task), "again", by))
	}},
	{name: "PassCard, which the card waiting on it sees", prep: worked("verifying"), run: func(e *seeded, by core.Actor) error {
		return one(e.st.PassCard(e.ctx, k(task), "green", by))
	}},
	{name: "BlockCard", prep: worked("processing"), run: func(e *seeded, by core.Actor) error {
		return one(e.st.BlockCard(e.ctx, k(task), "which one?", core.BlockQuestion, by))
	}},
	{name: "Unblock",
		prep: func(e *seeded) core.Actor {
			e.must(e.st.BlockCard(e.ctx, k(task), "which one?", core.BlockQuestion, e.work(task, "processing")))
			return apptest.Ada
		},
		run: func(e *seeded, by core.Actor) error {
			return one(e.st.Unblock(e.ctx, k(task), "queued", "this one", by))
		}},
	{name: "LinkCard", prep: worked("processing"), run: func(e *seeded, by core.Actor) error {
		return one(e.st.LinkCard(e.ctx, k(task), new("feat/x"), new("https://github.com/cmj/cardout/pull/9"), by))
	}},
	{name: "StackCard", run: func(e *seeded, by core.Actor) error { return one(e.st.StackCard(e.ctx, k(loose), new(k(task)), by)) }},
	{name: "DependCard", run: func(e *seeded, by core.Actor) error {
		return one(e.st.DependCard(e.ctx, k(loose), []string{k(task), k(loose2)}, by))
	}},
	{name: "CloseCard, which blocks the card stacked on it and stays in the way of the one waiting", run: func(e *seeded, by core.Actor) error {
		return closed(e.st.CloseCard(e.ctx, k(task), "dropped", by))
	}},
	{name: "CloseLanded, which starts the stacked card's merge checks over",
		prep: func(e *seeded) core.Actor {
			e.work(stacked, "passed")
			return apptest.Ada
		},
		run: func(e *seeded, by core.Actor) error { return closed(e.st.CloseLanded(e.ctx, k(task), "landed", by)) }},
	{name: "CloseMerged",
		prep: func(e *seeded) core.Actor {
			for _, id := range []int{task, loose} {
				e.work(id, "passed")
			}
			if _, err := e.st.MergeReport(e.ctx, apptest.RepoA, []string{k(task), k(loose)}, nil, apptest.Worker); err != nil {
				e.t.Fatal(err)
			}
			return apptest.Ada
		},
		run: func(e *seeded, by core.Actor) error { return many(e.st.CloseMerged(e.ctx, apptest.RepoA, "tidy", by)) }},
	{name: "MergeReport, which the cards waiting and stacked on the landed one see",
		prep: func(e *seeded) core.Actor {
			e.work(task, "passed")
			e.work(stacked, "passed")
			e.work(loose, "passed")
			return apptest.Worker
		},
		run: func(e *seeded, by core.Actor) error {
			_, err := e.st.MergeReport(e.ctx, apptest.RepoA, []string{k(task)}, []string{k(loose), k(loose2)}, by)
			return err
		}},
	{name: "MergeCheck",
		prep: func(e *seeded) core.Actor {
			e.work(task, "passed")
			e.work(loose, "passed")
			return apptest.Worker
		},
		run: func(e *seeded, by core.Actor) error {
			_, err := e.st.MergeCheck(e.ctx, apptest.RepoA, core.MergeScan{Landed: []core.Landing{{Key: k(task)}}, Checked: []string{k(loose)}}, by)
			return err
		}},

	// Why the rest carry no flag.
	{name: "UpdateCard parent, which empties the goal it left", want: stale, prep: worked("queued"), run: func(e *seeded, by core.Actor) error {
		for _, id := range []int{waiter, stacked} {
			e.must(e.st.UpdateCard(e.ctx, k(id), core.CardPatch{SetParent: true}, apptest.Ada))
		}
		return one(e.st.UpdateCard(e.ctx, k(task), core.CardPatch{SetParent: true, Parent: new(k(spare))}, apptest.Ada))
	}},
	{name: "UpdateCard type", want: unflagged, run: func(e *seeded, by core.Actor) error {
		return one(e.st.UpdateCard(e.ctx, k(loose), core.CardPatch{Type: new("bug")}, by))
	}},
	{name: "ConvertCard", want: unflagged, run: func(e *seeded, by core.Actor) error {
		_, err := e.st.ConvertCard(e.ctx, k(story), core.Convert{Type: "task", Mode: core.ModeDetach}, by)
		return err
	}},
	{name: "QueueCard an epic, one change for each card it queued", want: stale, run: func(e *seeded, by core.Actor) error {
		return many(e.st.QueueCard(e.ctx, k(epic), "", by))
	}},
	{name: "MoveCard into a gap with no rank left", want: resync,
		prep: func(e *seeded) core.Actor {
			// each move between the same two cards halves the gap: the next one finds it used up
			for i := 0; ; i++ {
				out, err := e.st.MoveCard(e.ctx, k([]int{loose, loose2}[i%2]), core.Target{After: k(epic)}, apptest.Ada)
				if err != nil {
					e.t.Fatal(err)
				}
				var ranks []int64
				for _, c := range out.Cards[:3] {
					ranks = append(ranks, c.Rank)
				}
				if out.Respaced {
					e.t.Fatalf("move %d respaced before the row's own", i)
				}
				if ranks[1]-ranks[0] == 1 {
					return apptest.Ada
				}
			}
		},
		run: func(e *seeded, by core.Actor) error {
			out, err := e.st.MoveCard(e.ctx, k(loose3), core.Target{After: k(epic)}, by)
			if err == nil && !out.Respaced {
				e.t.Error("the move did not respace")
			}
			return err
		}},
}

// TestCompleteChangesPatchToTheFullList is the rule a complete change rests on: after each
// write, the cards its changes name, read again with what derives from them and patched into
// the board from before the write, are the board a full list gives.
func TestCompleteChangesPatchToTheFullList(t *testing.T) {
	for _, w := range writes {
		t.Run(w.name, func(t *testing.T) {
			e := newSeeded(t)
			by := apptest.Ada
			if w.prep != nil {
				by = w.prep(e)
			}
			before := e.list()
			ch, cancel := subscribe(t, e.b, apptest.RepoA)
			defer cancel()
			if err := w.run(e, by); err != nil {
				t.Fatal(err)
			}
			after := e.list()
			var changes []Change
			for len(ch) > 0 {
				changes = append(changes, <-ch)
			}
			if len(changes) == 0 {
				t.Fatal("nothing published")
			}
			if len(differing(before, after)) == 0 {
				t.Fatal("the write changed no card: the row proves nothing")
			}
			var keys []string
			for _, c := range changes {
				if w.want == resync {
					if c.Kind != "resync" || c.Complete || len(changes) != 1 {
						t.Fatalf("changes = %+v, want one resync", changes)
					}
					return
				}
				if c.Kind != "cards" || c.Complete != (w.want == complete) {
					t.Fatalf("change = %+v, want cards with complete %v", c, w.want == complete)
				}
				keys = append(keys, c.Keys...)
				if got := patched(before, c.Keys, e.list(c.Keys...)); w.want == stale && reflect.DeepEqual(got, after) {
					t.Errorf("patching in %v alone gives the full list: the row does not show why it has no flag", c.Keys)
				}
			}
			if w.want != complete {
				return
			}
			if got := patched(before, keys, e.list(keys...)); !reflect.DeepEqual(got, after) {
				t.Errorf("patching in %v leaves %v different from the full list (it changed %v)", keys, differing(got, after), differing(before, after))
			}
		})
	}
}

// TestCompleteRemovesWhatIsGone: a named key the list no longer holds leaves the patched board.
func TestCompleteRemovesWhatIsGone(t *testing.T) {
	e := newSeeded(t)
	board := e.list()
	gone := core.Card{Key: "CO-" + apptest.RepoA + "-99", ID: 99, Rank: -1}
	if got := patched(append([]core.Card{gone}, board...), []string{gone.Key}, e.list(gone.Key)); !reflect.DeepEqual(got, board) {
		t.Errorf("patched = %v, want the board without %s", differing(got, board), gone.Key)
	}
}

// TestChangeWireForm: complete is on the wire only when set, and true.
func TestChangeWireForm(t *testing.T) {
	for want, c := range map[string]Change{
		`{"repo":"772154CE","kind":"cards","keys":["CO-772154CE-1"],"complete":true}`: {Repo: "772154CE", Kind: "cards", Keys: []string{"CO-772154CE-1"}, Complete: true, Workspace: 1},
		`{"repo":"772154CE","kind":"cards","keys":["CO-772154CE-1"]}`:                 {Repo: "772154CE", Kind: "cards", Keys: []string{"CO-772154CE-1"}},
		`{"repo":"772154CE","kind":"resync"}`:                                         {Repo: "772154CE", Kind: "resync"},
	} {
		if got, err := json.Marshal(c); err != nil || string(got) != want {
			t.Errorf("Marshal(%+v) = %s, %v, want %s", c, got, err, want)
		}
	}
}

// TestNotifyingCompleteNeedsKeys: a merge check that changed no card publishes no keys, and a
// change without keys is not complete.
func TestNotifyingCompleteNeedsKeys(t *testing.T) {
	e := newSeeded(t)
	ch, cancel := subscribe(t, e.b, apptest.RepoA)
	defer cancel()
	if _, err := e.st.MergeReport(e.ctx, apptest.RepoA, nil, []string{k(task)}, apptest.Worker); err != nil {
		t.Fatal(err)
	}
	if c := apptest.Recv(t, ch); c.Kind != "cards" || len(c.Keys) != 0 || c.Complete {
		t.Errorf("change = %+v, want cards with no keys and no flag", c)
	}
}
