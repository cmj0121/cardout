package sqlstore

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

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

// TestReply: an agent without the pick replies to any card but a closed one, and the holder's pick,
// lease and token stay as they were.
func TestReply(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	for _, st := range core.Statuses {
		setStatus(t, s, ka(8), st)
		card, err := s.Reply(ctx, ka(8), " yes ", agentB)
		if st == "closed" {
			wantCode(t, err, core.Forbidden)
			continue
		}
		if err != nil {
			t.Fatalf("reply to a %s card: %v", st, err)
		}
		if e := last(card); e.Kind != "reply" || e.Text != "yes" || e.Actor != agentB || e.From != "" || e.To != "" ||
			card.Status != st || card.UpdatedAt != e.At {
			t.Fatalf("reply to a %s card = %+v, card %+v", st, e, card)
		}
	}

	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	before := getCard(t, s, ka(3))
	card, err := s.Reply(ctx, ka(3), "from outside", agentB)
	if err != nil {
		t.Fatal(err)
	}
	if card.Pick == nil || *card.Pick != *before.Pick {
		t.Fatalf("pick = %+v, want %+v", card.Pick, before.Pick)
	}
	_, err = s.Reply(ctx, ka(3), "from the holder", agentA)
	wantCode(t, err, core.Forbidden)
	if !strings.Contains(err.Error(), "pick_token") {
		t.Errorf("holder's reply = %v, want it to name pick_token", err)
	}
	if _, err := s.Comment(ctx, ka(3), "still mine", claude); err != nil {
		t.Errorf("the holder's token after a reply: %v", err)
	}

	for _, tc := range []struct {
		key, text string
		by        core.Actor
		code      core.Code
	}{
		{ka(4), " ", agentB, core.Invalid},
		{ka(4), strings.Repeat("x", core.MaxEventText+1), agentB, core.Invalid},
		{ka(4), "x", human, core.Invalid},
		{ka(99), "x", agentB, core.NotFound},
	} {
		_, err := s.Reply(ctx, tc.key, tc.text, tc.by)
		wantCode(t, err, tc.code)
	}
}

func TestEditCard(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	for key, ac := range map[string]string{ // a queued task, and the epic queued above it
		ka(3): "Changed ac, confirmed by the user; it was:\n\n```\n- works\n```",
		ka(1): "Changed ac, confirmed by the user; it was empty",
	} {
		before := getCard(t, s, key)
		edit, err := s.PreviewEdit(ctx, key, core.TextPatch{Subject: new(" New "), Summary: new("why"), AC: &[]string{"one"}})
		if err != nil {
			t.Fatal(err)
		}
		if after := getCard(t, s, key); after.Subject != before.Subject || after.UpdatedAt != before.UpdatedAt || len(after.Activity) != len(before.Activity) {
			t.Fatalf("the preview wrote: %+v", after)
		}
		card, err := s.EditCard(ctx, key, edit, agentB)
		if err != nil {
			t.Fatal(err)
		}
		if card.Subject != "New" || card.Summary != "why" || !slices.Equal(card.AC, []string{"one"}) || card.Status != "queued" {
			t.Fatalf("card = %+v", card)
		}
		var texts []string
		for _, e := range card.Activity[len(before.Activity):] {
			if e.Kind != "edit" || e.Actor != agentB || e.At != card.UpdatedAt {
				t.Fatalf("event = %+v", e)
			}
			texts = append(texts, e.Text)
		}
		if want := []string{"Changed subject, confirmed by the user; it was:\n\n```\n" + before.Subject + "\n```",
			"Changed summary, confirmed by the user; it was empty", ac}; !slices.Equal(texts, want) {
			t.Fatalf("texts = %q, want %q", texts, want)
		}

		// the same confirmation does not write twice
		_, err = s.EditCard(ctx, key, edit, agentB)
		wantCode(t, err, core.Conflict)
	}

	cleared, err := s.PreviewEdit(ctx, ka(3), core.TextPatch{AC: &[]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if card, err := s.EditCard(ctx, ka(3), cleared, agentB); err != nil || card.AC == nil || len(card.AC) != 0 {
		t.Fatalf("cleared = %+v, %v", card, err)
	}
}

// TestEditCardChecksAgain: what changed between the preview and the write refuses the write.
func TestEditCardChecksAgain(t *testing.T) {
	ctx := context.Background()
	patch := func(p core.CardPatch) func(*testing.T, *SQL) {
		return func(t *testing.T, s *SQL) {
			t.Helper()
			if _, err := s.UpdateCard(ctx, ka(3), p, human); err != nil {
				t.Fatal(err)
			}
		}
	}
	status := func(to string) func(*testing.T, *SQL) {
		return func(t *testing.T, s *SQL) { t.Helper(); setStatus(t, s, ka(3), to) }
	}
	picked := func(t *testing.T, s *SQL) {
		t.Helper()
		giveAC(t, s, ka(3))
		queue(t, s, ka(3))
		mustPick(t, s, ka(3), agentA)
	}
	for _, tc := range []struct {
		name, key string
		change    func(t *testing.T, s *SQL)
		code      core.Code
		names     string // what the refusal names
	}{
		{"subject changed", ka(3), patch(core.CardPatch{Subject: new("theirs")}), core.Conflict, ka(3)},
		{"summary changed", ka(3), patch(core.CardPatch{Summary: new("theirs")}), core.Conflict, ka(3)},
		{"ac changed", ka(3), patch(core.CardPatch{AC: &[]string{"theirs"}}), core.Conflict, ka(3)},
		{"started", ka(3), status("processing"), core.Forbidden, "processing"},
		{"closed", ka(3), status("closed"), core.Forbidden, "closed"},
		{"picked", ka(3), picked, core.Forbidden, agentA.Name},
		{"queued epic over a processing grandchild", ka(1), status("processing"), core.Forbidden, ka(3)},
		{"queued epic over a picked grandchild", ka(1), picked, core.Forbidden, ka(3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			p := core.TextPatch{Subject: new("mine")}
			edit, err := s.PreviewEdit(ctx, tc.key, p)
			if err != nil {
				t.Fatal(err)
			}
			tc.change(t, s)
			before := getCard(t, s, tc.key)
			if tc.key == ka(1) && before.Status != "queued" {
				t.Fatalf("the epic is %s, want queued", before.Status)
			}
			_, err = s.EditCard(ctx, tc.key, edit, agentB)
			wantCode(t, err, tc.code)
			if !strings.Contains(err.Error(), tc.names) {
				t.Errorf("EditCard = %v, want it to name %s", err, tc.names)
			}
			if tc.code == core.Forbidden {
				_, err = s.PreviewEdit(ctx, tc.key, p)
				wantCode(t, err, tc.code)
			}
			if after := getCard(t, s, tc.key); after.Subject != before.Subject || len(after.Activity) != len(before.Activity) {
				t.Fatalf("the refused edit wrote: %+v", after)
			}
		})
	}
}

// TestEditCardPastPick: a pick whose lease ran out and a closed card beneath an epic do not stop
// an edit.
func TestEditCardPastPick(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)
	setStatus(t, s, ka(4), "closed")
	clock.advance(24 * time.Hour)
	for _, key := range []string{ka(1), ka(3)} {
		edit, err := s.PreviewEdit(ctx, key, core.TextPatch{Subject: new("mine")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.EditCard(ctx, key, edit, agentB); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEditCardRejects(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	was := core.TextOf(getCard(t, s, ka(3)))
	_, err := s.PreviewEdit(ctx, ka(3), core.TextPatch{})
	wantCode(t, err, core.Invalid)
	_, err = s.PreviewEdit(ctx, ka(99), core.TextPatch{Subject: new("x")})
	wantCode(t, err, core.NotFound)
	_, err = s.EditCard(ctx, ka(3), core.CardEdit{Before: was, After: core.CardText{Subject: "mine"}}, human)
	wantCode(t, err, core.Invalid)
	_, err = s.EditCard(ctx, ka(3), core.CardEdit{Before: was, After: was}, agentB)
	wantCode(t, err, core.Invalid)
	_, err = s.EditCard(ctx, ka(3), core.CardEdit{Before: was}, agentB) // no subject
	wantCode(t, err, core.Invalid)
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

func TestConcurrentCreateAndMove(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	addRepo(t, s, repoA, "a")
	first := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "first"})
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Go(func() {
			c, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: fmt.Sprintf("c%d", i)}, human)
			if err != nil {
				errs <- fmt.Errorf("CreateCard %d: %w", i, err)
				return
			}
			if _, err := s.MoveCard(ctx, c.Key, core.Target{Before: first.Key}, human); err != nil {
				errs <- fmt.Errorf("MoveCard %s: %w", c.Key, err)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	cards, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != n+1 {
		t.Fatalf("%d cards, want %d", len(cards), n+1)
	}
	ids := map[int]bool{}
	for _, c := range cards {
		if ids[c.ID] {
			t.Fatalf("duplicate id %d", c.ID)
		}
		ids[c.ID] = true
	}
	slices.SortFunc(cards, func(a, b core.Card) int { return cmp.Compare(a.Rank, b.Rank) })
	wantRanks(t, cards)
	if cards[n].Key != first.Key {
		t.Fatalf("last card = %s, want %s", cards[n].Key, first.Key)
	}
}

// UpdateCard stacks a card as StackCard does, and clears the stack on a blank base.
func TestUpdateCardStackedOn(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	_, err := s.UpdateCard(ctx, ka(2), core.CardPatch{SetStackedOn: true, StackedOn: new(ka(3))}, human)
	wantCode(t, err, core.Invalid)
	c, err := s.UpdateCard(ctx, ka(3), core.CardPatch{SetStackedOn: true, StackedOn: new(" " + strings.ToLower(ka(4)) + " ")}, human)
	if err != nil || c.StackedOn == nil || *c.StackedOn != ka(4) || last(c).Text != "Stacked on "+ka(4) {
		t.Fatalf("stacked = %+v, %v", c.StackedOn, err)
	}
	c, err = s.UpdateCard(ctx, ka(3), core.CardPatch{SetStackedOn: true, StackedOn: new("  ")}, human)
	if err != nil || c.StackedOn != nil || last(c).Text != "Stack cleared" {
		t.Fatalf("cleared = %+v, %v", c.StackedOn, err)
	}
}
