package sqlstore

import (
	"context"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestCreateCardHierarchy(t *testing.T) {
	s := fixture(t) // 1 epic, 2 story, 3 task
	ctx := context.Background()
	bad := []struct{ typ, parent, reason string }{
		{"epic", ka(1), "an epic must be top-level"},
		{"story", ka(2), "a story can sit only beneath an epic, not beneath a story"},
		{"story", ka(3), "not beneath a task"},
		{"task", ka(1), "a task can sit only beneath a story, not beneath an epic"},
		{"bug", ka(3), "a bug can sit only beneath a story, not beneath a task"},
	}
	for _, b := range bad {
		_, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: b.typ, Subject: "x", Parent: new(b.parent)}, human)
		wantCode(t, err, core.Invalid)
		if err == nil || !strings.Contains(err.Error(), b.reason) {
			t.Errorf("%s beneath %s: %v, want %q", b.typ, b.parent, err, b.reason)
		}
	}
	for _, in := range []core.NewCard{
		{Type: "epic", Subject: "top"},
		{Type: "story", Subject: "top"},
		{Type: "task", Subject: "top"},
		{Type: "story", Subject: "under epic", Parent: new(ka(1))},
		{Type: "bug", Subject: "under story", Parent: new(ka(2))},
	} {
		in.Repo = repoA
		if c := mustCreate(t, s, in); c.HierarchyViolation != nil {
			t.Errorf("%s %q violation = %q", c.Type, c.Subject, *c.HierarchyViolation)
		}
	}
}

func TestCreateTreeHierarchy(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	before, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	bad := []struct {
		parent *string
		root   core.NewTree
		reason string
	}{
		{nil, core.NewTree{Type: "epic", Subject: "e", Children: []core.NewTree{{Type: "task", Subject: "deep"}}}, `"deep": a task can sit only beneath a story`},
		{nil, core.NewTree{Type: "epic", Subject: "e", Children: []core.NewTree{{Type: "story", Subject: "s", Children: []core.NewTree{{Type: "story", Subject: "inner"}}}}}, `"inner": a story can sit only beneath an epic`},
		{nil, core.NewTree{Type: "task", Subject: "t", Children: []core.NewTree{{Type: "bug", Subject: "b"}}}, `"b": a bug can sit only beneath a story, not beneath a task`},
		{new(ka(1)), core.NewTree{Type: "task", Subject: "t"}, "a task can sit only beneath a story, not beneath an epic"},
		{new(ka(2)), core.NewTree{Type: "epic", Subject: "e"}, "an epic must be top-level"},
	}
	for _, b := range bad {
		_, err := s.CreateTree(ctx, repoA, b.parent, b.root, agentA)
		wantCode(t, err, core.Invalid)
		if err == nil || !strings.Contains(err.Error(), b.reason) {
			t.Errorf("tree %q: %v, want %q", b.root.Subject, err, b.reason)
		}
	}
	if after, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA}); len(after) != len(before) {
		t.Fatalf("rejected trees left %d cards, want %d", len(after), len(before))
	}
	full := core.NewTree{Type: "epic", Subject: "e", Children: []core.NewTree{
		{Type: "story", Subject: "s", Children: []core.NewTree{{Type: "task", Subject: "t"}, {Type: "bug", Subject: "b"}}},
	}}
	if _, err := s.CreateTree(ctx, repoA, nil, full, agentA); err != nil {
		t.Fatalf("epic, story, task tree: %v", err)
	}
	if _, err := s.CreateTree(ctx, repoA, new(ka(1)), core.NewTree{Type: "story", Subject: "s", Children: []core.NewTree{{Type: "task", Subject: "t"}}}, agentA); err != nil {
		t.Fatalf("story tree beneath an epic: %v", err)
	}
}

func TestUpdateCardHierarchy(t *testing.T) {
	s := fixture(t) // 1 epic ─ 2 story ─ 3 task, 4 task, 5 bug; 1 ─ 6 story ─ 7 task
	ctx := context.Background()
	bad := []struct {
		key    string
		patch  core.CardPatch
		reason string
	}{
		{ka(3), core.CardPatch{SetParent: true, Parent: new(ka(1))}, "a task can sit only beneath a story, not beneath an epic"},
		{ka(3), core.CardPatch{SetParent: true, Parent: new(ka(4))}, "not beneath a task"},
		{ka(6), core.CardPatch{SetParent: true, Parent: new(ka(2))}, "a story can sit only beneath an epic"},
		{ka(6), core.CardPatch{Type: new("epic")}, "an epic must be top-level"},
		{ka(2), core.CardPatch{Type: new("task")}, "a task can sit only beneath a story"},
		{ka(1), core.CardPatch{Type: new("story")}, ka(1) + " has a story beneath it"},
		{ka(3), core.CardPatch{Type: new("story")}, "a story can sit only beneath an epic, not beneath a story"},
	}
	for _, b := range bad {
		_, err := s.UpdateCard(ctx, b.key, b.patch, human)
		wantCode(t, err, core.Invalid)
		if err == nil || !strings.Contains(err.Error(), b.reason) {
			t.Errorf("%s %+v: %v, want %q", b.key, b.patch, err, b.reason)
		}
	}
	// A story turned epic must leave its parent, and its tasks may not stay beneath an epic.
	if _, err := s.UpdateCard(ctx, ka(6), core.CardPatch{Type: new("epic"), SetParent: true, Parent: nil}, human); err == nil ||
		!strings.Contains(err.Error(), ka(6)+" has a task beneath it") {
		t.Errorf("story with tasks turned top-level epic = %v", err)
	}
	if _, err := s.UpdateCard(ctx, ka(3), core.CardPatch{SetParent: true, Parent: new(ka(6))}, human); err != nil {
		t.Fatalf("task to another story: %v", err)
	}
	if _, err := s.UpdateCard(ctx, ka(4), core.CardPatch{SetParent: true, Parent: nil}, human); err != nil {
		t.Fatalf("task to the top level: %v", err)
	}
	if _, err := s.UpdateCard(ctx, ka(4), core.CardPatch{Type: new("story"), SetParent: true, Parent: new(ka(1))}, human); err != nil {
		t.Fatalf("top-level task turned story beneath the epic: %v", err)
	}
}

func TestLegacyHierarchyViolation(t *testing.T) {
	s := fixture(t) // task 8 sits beneath epic 1, filed before the rule
	ctx := context.Background()
	c := getCard(t, s, ka(8))
	if c.HierarchyViolation == nil || *c.HierarchyViolation != "a task can sit only beneath a story, not beneath an epic" {
		t.Fatalf("legacy task violation = %v", c.HierarchyViolation)
	}
	list, _ := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	for _, c := range list {
		if flagged := c.HierarchyViolation != nil; flagged != (c.Key == ka(8)) {
			t.Errorf("%s flagged %v", c.Key, flagged)
		}
	}
	tree, err := s.Tree(ctx, ka(1))
	if err != nil {
		t.Fatal(err)
	}
	if last := tree.Children[len(tree.Children)-1].Card; last.Key != ka(8) || last.HierarchyViolation == nil {
		t.Errorf("tree child %s violation = %v", last.Key, last.HierarchyViolation)
	}

	ac := []string{"still editable"}
	edited, err := s.UpdateCard(ctx, ka(8), core.CardPatch{Subject: new("renamed"), Summary: new("s"), AC: &ac, SetBranch: true, Branch: new("feat/x")}, human)
	if err != nil {
		t.Fatalf("editing a legacy card: %v", err)
	}
	if edited.Subject != "renamed" || edited.Parent == nil || *edited.Parent != ka(1) || edited.HierarchyViolation == nil {
		t.Fatalf("edited legacy card = %+v", edited)
	}
	// Keeping the parent it has is no move, so passing it again is not checked either.
	if _, err := s.UpdateCard(ctx, ka(8), core.CardPatch{SetParent: true, Parent: new(ka(1))}, human); err != nil {
		t.Fatalf("same parent again: %v", err)
	}
	// Moving it to the top level clears the flag.
	if c, err := s.UpdateCard(ctx, ka(8), core.CardPatch{SetParent: true, Parent: nil}, human); err != nil || c.HierarchyViolation != nil {
		t.Fatalf("moved to the top level = %v, %v", c.HierarchyViolation, err)
	}
}
