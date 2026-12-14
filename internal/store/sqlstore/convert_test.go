package sqlstore

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

// convertOK converts key and fails the test on an error.
func convertOK(t *testing.T, s *SQL, key string, in core.Convert) core.Conversion {
	t.Helper()
	conv, err := s.ConvertCard(context.Background(), key, in, human)
	if err != nil {
		t.Fatalf("ConvertCard %s %+v: %v", key, in, err)
	}
	return conv
}

// wantPlace checks key's type and parent, and that it sits where the hierarchy allows.
func wantPlace(t *testing.T, s *SQL, key, typ string, parent *string) core.Card {
	t.Helper()
	c := getCard(t, s, key)
	if c.Type != typ || !core.EqualPtr(c.Parent, parent) {
		t.Errorf("%s = %s beneath %v, want %s beneath %v", key, c.Type, where(c.Parent), typ, where(parent))
	}
	if c.HierarchyViolation != nil {
		t.Errorf("%s misplaced: %s", key, *c.HierarchyViolation)
	}
	return c
}

func where(p *string) string {
	if p == nil {
		return "<top>"
	}
	return *p
}

func changedKeys(conv core.Conversion) []string {
	out := make([]string, len(conv.Changes))
	for i, c := range conv.Changes {
		out[i] = c.Key
	}
	slices.Sort(out)
	return out
}

// events counts the activity events of every card of repoA.
func events(t *testing.T, s *SQL) map[string]int {
	t.Helper()
	list, err := s.ListCards(context.Background(), core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, c := range list {
		out[c.Key] = len(getCard(t, s, c.Key).Activity)
	}
	return out
}

// wantLogged checks every card conv changed got an activity event since before was counted.
func wantLogged(t *testing.T, s *SQL, before map[string]int, conv core.Conversion) {
	t.Helper()
	for _, ch := range conv.Changes {
		if n := len(getCard(t, s, ch.Key).Activity); n <= before[ch.Key] {
			t.Errorf("%s has no new event", ch.Key)
		}
	}
}

func TestConvertDemote(t *testing.T) {
	s := fixture(t) // 1 epic ─ 2 story ─ 3 task, 4 task, 5 bug; 1 ─ 6 story ─ 7 task; 8 task beneath 1 (legacy)
	before := events(t, s)
	conv := convertOK(t, s, ka(1), core.Convert{Type: "story", Mode: core.ModeDemote})
	if conv.Repo != repoA || conv.DryRun {
		t.Errorf("conversion = %+v", conv)
	}
	wantPlace(t, s, ka(1), "story", nil)
	wantPlace(t, s, ka(2), "task", new(ka(1)))
	wantPlace(t, s, ka(6), "task", new(ka(1)))
	for _, k := range []string{ka(3), ka(4), ka(7), ka(8)} {
		wantPlace(t, s, k, "task", new(ka(1)))
	}
	wantPlace(t, s, ka(5), "bug", new(ka(1)))
	want := []string{ka(1), ka(2), ka(3), ka(4), ka(5), ka(6), ka(7)}
	slices.Sort(want)
	if got := changedKeys(conv); !slices.Equal(got, want) {
		t.Errorf("changed = %v, want %v", got, want)
	}
	for _, ch := range conv.Changes {
		if ch.Key == ka(2) && (ch.FromType != "story" || ch.ToType != "task" || where(ch.FromParent) != ka(1) || where(ch.ToParent) != ka(1)) {
			t.Errorf("change of %s = %+v", ka(2), ch)
		}
		if ch.Key == ka(3) && (where(ch.FromParent) != ka(2) || where(ch.ToParent) != ka(1) || ch.ToType != "task") {
			t.Errorf("change of %s = %+v", ka(3), ch)
		}
	}
	wantLogged(t, s, before, conv)
	if e := last(getCard(t, s, ka(1))); e.Kind != "edit" || e.Text != "Converted from an epic to a story (mode demote)" {
		t.Errorf("last event of %s = %+v", ka(1), e)
	}
}

func TestConvertDetach(t *testing.T) {
	s := fixture(t)
	setStatus(t, s, ka(3), "queued")
	before := events(t, s)
	conv := convertOK(t, s, ka(1), core.Convert{Type: "story", Mode: core.ModeDetach})
	// The stories leave the epic, now a story with nothing beneath it: an empty goal.
	c := wantPlace(t, s, ka(1), "story", nil)
	if c.Status != "initial" || c.Derived {
		t.Errorf("emptied %s = %s derived %v", ka(1), c.Status, c.Derived)
	}
	wantPlace(t, s, ka(2), "story", nil)
	wantPlace(t, s, ka(6), "story", nil)
	wantPlace(t, s, ka(8), "task", nil)
	wantPlace(t, s, ka(3), "task", new(ka(2)))
	for _, ch := range conv.Changes {
		if ch.Key == ka(1) && (ch.FromStatus != "queued" || ch.ToStatus != "initial") {
			t.Errorf("change of %s = %+v", ka(1), ch)
		}
	}
	wantLogged(t, s, before, conv)

	// A story turned task leaves its epic, a task may not sit beneath one, and so do its cards.
	s = fixture(t)
	convertOK(t, s, ka(2), core.Convert{Type: "task", Mode: core.ModeDetach})
	wantPlace(t, s, ka(2), "task", nil)
	wantPlace(t, s, ka(3), "task", nil)
	wantPlace(t, s, ka(5), "bug", nil)
}

func TestConvertWrap(t *testing.T) {
	s := fixture(t)
	before := events(t, s)
	conv := convertOK(t, s, ka(6), core.Convert{Type: "epic", Mode: core.ModeWrap})
	wantPlace(t, s, ka(6), "epic", nil)
	var made core.CardChange
	for _, ch := range conv.Changes {
		if ch.Created {
			made = ch
		}
	}
	if made.Key != ka(9) || made.ToType != "story" || where(made.ToParent) != ka(6) || made.Subject != "story 6" || made.FromType != "" {
		t.Fatalf("created = %+v", made)
	}
	w := wantPlace(t, s, ka(9), "story", new(ka(6)))
	if !strings.Contains(last(w).Text, "Holds the cards that were beneath "+ka(6)) {
		t.Errorf("wrap event = %+v", w.Activity)
	}
	wantPlace(t, s, ka(7), "task", new(ka(9)))
	list, _ := s.ListCards(context.Background(), core.CardFilter{Repo: repoA})
	order := keys(list)
	if slices.Index(order, ka(9)) != slices.Index(order, ka(6))+1 {
		t.Errorf("order = %v, want %s right after %s", order, ka(9), ka(6))
	}
	wantRanks(t, list)
	wantLogged(t, s, before, conv)
}

func TestConvertPromote(t *testing.T) {
	s := fixture(t)
	setStatus(t, s, ka(7), "queued")
	convertOK(t, s, ka(6), core.Convert{Type: "epic", Mode: core.ModePromote})
	wantPlace(t, s, ka(6), "epic", nil)
	// task 7 is a story now, with nothing beneath it: an empty goal from initial.
	if c := wantPlace(t, s, ka(7), "story", new(ka(6))); c.Status != "initial" {
		t.Errorf("promoted %s status = %s", ka(7), c.Status)
	}

	// A card that depends on another, or one another depends on, must stay a task or bug.
	s = fixture(t)
	if _, err := s.UpdateCard(context.Background(), ka(7), core.CardPatch{DependsOn: &[]string{ka(3)}}, human); err != nil {
		t.Fatal(err)
	}
	_, err := s.ConvertCard(context.Background(), ka(6), core.Convert{Type: "epic", Mode: core.ModePromote}, human)
	wantCode(t, err, core.Invalid)
	if !strings.Contains(err.Error(), ka(7)+": a card with dependencies") {
		t.Errorf("err = %v", err)
	}
	_, err = s.ConvertCard(context.Background(), ka(3), core.Convert{Type: "story"}, human)
	wantCode(t, err, core.Invalid)
	if !strings.Contains(err.Error(), ka(7)+" depends on this card") {
		t.Errorf("err = %v", err)
	}
}

func TestConvertLevelWithoutCards(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	// task <-> bug takes no mode.
	convertOK(t, s, ka(3), core.Convert{Type: "bug"})
	wantPlace(t, s, ka(3), "bug", new(ka(2)))
	_, err := s.ConvertCard(ctx, ka(3), core.Convert{Type: "task", Mode: core.ModeDetach}, human)
	wantCode(t, err, core.Invalid)

	// A task turned story may not stay beneath a story: it moves up to the epic, and its queued
	// status means nothing for a goal, so it starts over from initial.
	setStatus(t, s, ka(4), "queued")
	before := events(t, s)
	conv := convertOK(t, s, ka(4), core.Convert{Type: "story"})
	if c := wantPlace(t, s, ka(4), "story", new(ka(1))); c.Status != "initial" {
		t.Errorf("%s status = %s", ka(4), c.Status)
	}
	if !slices.ContainsFunc(getCard(t, s, ka(4)).Activity, func(e core.Event) bool {
		return e.From == "queued" && e.To == "initial" && strings.Contains(e.Text, "starts over")
	}) {
		t.Errorf("%s has no status reset event", ka(4))
	}
	wantLogged(t, s, before, conv)

	// An empty story turned task starts over from initial too, and leaves the epic.
	empty := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "story", Subject: "empty", Parent: new(ka(1))})
	setStatus(t, s, empty.Key, "blocked")
	convertOK(t, s, empty.Key, core.Convert{Type: "task"})
	if c := getCard(t, s, empty.Key); c.Status != "initial" || c.Parent != nil {
		t.Errorf("empty story turned task = %s beneath %v", c.Status, where(c.Parent))
	}
}

func TestConvertMovesGoalsLastCardAway(t *testing.T) {
	s := fixture(t)
	setStatus(t, s, ka(7), "queued") // story 6 and epic 1 derive queued from it
	before := events(t, s)
	conv := convertOK(t, s, ka(7), core.Convert{Type: "story"})
	wantPlace(t, s, ka(7), "story", new(ka(1)))
	six := getCard(t, s, ka(6))
	if six.Status != "initial" || six.Derived {
		t.Errorf("%s = %s derived %v, want an empty goal", ka(6), six.Status, six.Derived)
	}
	if !slices.ContainsFunc(six.Activity, func(e core.Event) bool { return strings.Contains(e.Text, "its last card, was moved away") }) {
		t.Errorf("%s has no emptied event", ka(6))
	}
	// epic 1 changed only through its cards; it still gets an event saying so.
	wantLogged(t, s, before, conv)
	if !slices.Contains(changedKeys(conv), ka(1)) {
		t.Fatalf("changed = %v, want %s", changedKeys(conv), ka(1))
	}
	if e := last(getCard(t, s, ka(1))); !strings.Contains(e.Text, "Status now initial, as "+ka(7)+" was converted to a story") {
		t.Errorf("last event of %s = %+v", ka(1), e)
	}
}

func TestConvertRejects(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	bad := []struct {
		key    string
		in     core.Convert
		code   core.Code
		reason string
	}{
		{ka(1), core.Convert{Type: "saga"}, core.Invalid, "bad type saga"},
		{ka(1), core.Convert{Type: "epic"}, core.Invalid, "is already an epic"},
		{ka(1), core.Convert{Type: "story"}, core.Invalid, "give a mode, one of demote, detach"},
		{ka(1), core.Convert{Type: "story", Mode: core.ModeWrap}, core.Invalid, "mode wrap does not fit turning an epic into a story"},
		{ka(1), core.Convert{Type: "story", Mode: "sideways"}, core.Invalid, "mode sideways does not fit"},
		{ka(6), core.Convert{Type: "epic", Mode: core.ModeDemote}, core.Invalid, "use one of wrap, promote, detach"},
		{ka(1), core.Convert{Type: "task", Mode: core.ModeDemote}, core.Invalid, "where it may not sit"},
		{ka(2), core.Convert{Type: "task", Mode: core.ModeDemote}, core.Invalid, "a task can sit only beneath a story, not beneath a task"},
		{ka(99), core.Convert{Type: "task"}, core.NotFound, "not found"},
	}
	for _, b := range bad {
		_, err := s.ConvertCard(ctx, b.key, b.in, human)
		wantCode(t, err, b.code)
		if !strings.Contains(err.Error(), b.reason) {
			t.Errorf("%s %+v: %v, want %q", b.key, b.in, err, b.reason)
		}
	}

	setPick(t, s, ka(3))
	setStatus(t, s, ka(4), "processing")
	setStatus(t, s, ka(7), "merged")
	_, err := s.ConvertCard(ctx, ka(1), core.Convert{Type: "story", Mode: core.ModeDetach}, human)
	wantCode(t, err, core.Forbidden)
	for _, k := range []string{ka(3), ka(4), ka(7)} {
		if !strings.Contains(err.Error(), k) {
			t.Errorf("forbidden %v does not name %s", err, k)
		}
	}
	if strings.Contains(err.Error(), ka(5)+",") || strings.HasSuffix(err.Error(), ka(5)) {
		t.Errorf("forbidden %v names %s", err, ka(5))
	}
	setStatus(t, s, ka(8), "closed")
	_, err = s.ConvertCard(ctx, ka(8), core.Convert{Type: "bug"}, human)
	wantCode(t, err, core.Forbidden)

	// Nothing of a rejected conversion stays.
	if c := getCard(t, s, ka(1)); c.Type != "epic" {
		t.Errorf("%s = %s after rejected conversions", ka(1), c.Type)
	}
}

func TestConvertDryRunWritesNothing(t *testing.T) {
	ctx := context.Background()
	for _, in := range []core.Convert{
		{Type: "story", Mode: core.ModeDemote},
		{Type: "story", Mode: core.ModeDetach},
	} {
		s := fixture(t)
		before, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
		dry := in
		dry.DryRun = true
		plan := convertOK(t, s, ka(1), dry)
		if !plan.DryRun || len(plan.Changes) == 0 {
			t.Fatalf("dry run = %+v", plan)
		}
		after, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("dry run %s changed the board", in.Mode)
		}
		done := convertOK(t, s, ka(1), in)
		plan.DryRun = false
		if !reflect.DeepEqual(plan, done) {
			t.Errorf("dry run %s = %+v\nconversion = %+v", in.Mode, plan, done)
		}
	}

	// A wrap's dry run names the key the new card would get, and creates none.
	s := fixture(t)
	plan := convertOK(t, s, ka(6), core.Convert{Type: "epic", Mode: core.ModeWrap, DryRun: true})
	if !slices.ContainsFunc(plan.Changes, func(c core.CardChange) bool { return c.Created && c.Key == ka(9) }) {
		t.Errorf("wrap dry run = %+v", plan.Changes)
	}
	if _, err := s.GetCard(ctx, ka(9)); core.CodeOf(err) != core.NotFound {
		t.Errorf("dry run created %s: %v", ka(9), err)
	}
	if c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "next"}); c.Key != ka(9) {
		t.Errorf("next key after a dry run = %s, want %s", c.Key, ka(9))
	}
}
