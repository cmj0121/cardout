package sqlstore

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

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
