// Tests of filing a tree of cards.

package core

import (
	"slices"
	"strings"
	"testing"
)

func task(subject string, children ...NewTree) NewTree {
	return NewTree{Type: "task", Subject: subject, Children: children}
}

func TestTreeLimits(t *testing.T) {
	tree := NewTree{Type: "epic", Subject: "e", Children: []NewTree{
		{Type: "story", Subject: "s", Children: []NewTree{task("a"), task("b")}}, {Type: "story", Subject: "s2"}}}
	if n := TreeSize(tree); n != 5 {
		t.Errorf("TreeSize = %d, want 5", n)
	}
	if err := CheckTree(tree); err != nil {
		t.Error(err)
	}
	deep := task("1", task("2", task("3", task("4"))))
	if err := CheckTree(deep); CodeOf(err) != Invalid || err.Error() != "tree is deeper than 3 levels" {
		t.Errorf("deep: %v", err)
	}
	wide := task("root")
	for range MaxTreeNodes - 1 {
		wide.Children = append(wide.Children, task("c"))
	}
	if err := CheckTree(wide); err != nil {
		t.Errorf("%d cards: %v", MaxTreeNodes, err)
	}
	wide.Children = append(wide.Children, task("one too many"))
	if err := CheckTree(wide); CodeOf(err) != Invalid || err.Error() != "tree has more than 200 cards" {
		t.Errorf("wide: %v", err)
	}
}

func TestTreeRefs(t *testing.T) {
	ref := func(r string, children ...NewTree) NewTree {
		return NewTree{Type: "task", Subject: r, Ref: r, Children: children}
	}
	refs, err := TreeRefs([]NewTree{ref("a", ref("b"), task("no ref")), ref("c_1-x")})
	if err != nil || len(refs) != 3 || !refs["a"] || !refs["b"] || !refs["c_1-x"] {
		t.Fatalf("refs = %v, %v", refs, err)
	}
	for _, tc := range []struct {
		roots []NewTree
		say   string
	}{
		{[]NewTree{ref("1a")}, "must be a letter then up to 31 letters, digits, _ or -"},
		{[]NewTree{ref("a b")}, "must be a letter then"},
		{[]NewTree{ref("a" + strings.Repeat("b", 32))}, "must be a letter then"},
		{[]NewTree{ref("co-1")}, "must not start with CO-"},
		{[]NewTree{ref("a", ref("a"))}, `ref "a" is used twice`},
		{[]NewTree{ref("a"), ref("a")}, `ref "a" is used twice`},
	} {
		if _, err := TreeRefs(tc.roots); CodeOf(err) != Invalid || !strings.Contains(err.Error(), tc.say) {
			t.Errorf("%s: err = %v, want Invalid with %q", tc.roots[0].Ref, err, tc.say)
		}
	}
}

func TestResolveRefs(t *testing.T) {
	refs := map[string]bool{"a": true, "later": true}
	filed := map[string]string{"a": "CO-AAAAAAAA-1"}
	got, err := ResolveRefs([]string{" a ", "CO-AAAAAAAA-9", " other "}, refs, filed)
	if err != nil || !slices.Equal(got, []string{"CO-AAAAAAAA-1", "CO-AAAAAAAA-9", " other "}) {
		t.Errorf("resolved = %q, %v", got, err)
	}
	if got, err := ResolveRefs(nil, refs, filed); err != nil || len(got) != 0 {
		t.Errorf("none = %q, %v", got, err)
	}
	_, err = ResolveRefs([]string{"later"}, refs, filed)
	if CodeOf(err) != Invalid || !strings.Contains(err.Error(), "names a card filed later in this call") {
		t.Errorf("a ref not yet filed: %v", err)
	}
}

func TestValidateTree(t *testing.T) {
	story := func(children ...NewTree) NewTree { return NewTree{Type: "story", Subject: "s", Children: children} }
	for _, tc := range []struct {
		name string
		tree NewTree
		say  string // "" = valid
	}{
		{"a story of tasks", story(task("a"), NewTree{Type: "bug", Subject: "b", Agent: new("claude"), Model: new("opus")}), ""},
		{"a routine task", NewTree{Type: "task", Subject: "r", Routine: true}, ""},
		{"bad type", NewTree{Type: "chore", Subject: "x"}, "bad type chore"},
		{"no subject", task(" "), "subject is required"},
		{"bad agent", NewTree{Type: "task", Subject: "x", Agent: new("no good")}, "agent must start with a letter"},
		{"bad model", NewTree{Type: "task", Subject: "x", Model: new("no good")}, "model must start with a letter or digit"},
		{"bad step", NewTree{Type: "task", Subject: "x", Steps: &Steps{Plan: &StepSetting{Agent: new("no good")}}}, "steps.plan.agent must start with a letter"},
		{"a routine story", NewTree{Type: "story", Subject: "x", Routine: true}, "only a task can be routine, not a story"},
		{"a story beneath a story", story(NewTree{Type: "story", Subject: " inner "}), `"inner": a story can sit only beneath an epic, not beneath a story`},
		{"a bad card beneath", story(task("ok"), task("")), "subject is required"},
	} {
		err := ValidateTree(tc.tree)
		if tc.say == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		if CodeOf(err) != Invalid || !strings.Contains(err.Error(), tc.say) {
			t.Errorf("%s: err = %v, want Invalid with %q", tc.name, err, tc.say)
		}
	}
}

func TestCheckRoutine(t *testing.T) {
	for _, typ := range Types {
		if err := CheckRoutine(typ, false); err != nil {
			t.Errorf("%s, not routine: %v", typ, err)
		}
		if err := CheckRoutine(typ, true); (CodeOf(err) == Invalid) != (typ != "task") {
			t.Errorf("a routine %s: %v", typ, err)
		}
	}
}
