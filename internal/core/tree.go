// Filing a tree of cards: its limits, its refs and its checks.

package core

import (
	"regexp"
	"strings"
)

// NewTree is a card to file with the cards beneath it.
type NewTree struct {
	Type, Subject, Summary string
	AC                     []string
	Agent, Model           *string  // nil or blank = none
	Steps                  *Steps   // its own agent, model and skills per step; nil = none
	DependsOn              []string // keys of existing cards, or refs of cards filed earlier in the same call, this one waits on
	Routine                bool     // a routine task; a task only
	Ref                    string   // batch-local label later cards of the same call name in DependsOn; empty = none, not stored
	Children               []NewTree
}

// CreateTree limits: cards per tree and levels, the root being level 1.
const (
	MaxTreeNodes = 200
	MaxTreeDepth = 3 // epic, story, task: the deepest the hierarchy allows
)

// TreeSize is how many cards root holds, itself included.
func TreeSize(root NewTree) int {
	n := 1
	for _, c := range root.Children {
		n += TreeSize(c)
	}
	return n
}

// CheckTree rejects a tree of more than MaxTreeNodes cards or MaxTreeDepth levels.
func CheckTree(root NewTree) error {
	n := 0
	var walk func(t NewTree, depth int) error
	walk = func(t NewTree, depth int) error {
		if depth > MaxTreeDepth {
			return Errorf(Invalid, "tree is deeper than %d levels", MaxTreeDepth)
		}
		if n++; n > MaxTreeNodes {
			return Errorf(Invalid, "tree has more than %d cards", MaxTreeNodes)
		}
		for _, c := range t.Children {
			if err := walk(c, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(root, 1)
}

// refPattern is the shape of a batch-local ref.
var refPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,31}$`)

// TreeRefs returns every ref the roots declare, checking each one's format and that none repeats.
func TreeRefs(roots []NewTree) (map[string]bool, error) {
	refs := map[string]bool{}
	var walk func(t NewTree) error
	walk = func(t NewTree) error {
		if r := t.Ref; r != "" {
			if !refPattern.MatchString(r) {
				return Errorf(Invalid, "ref %q: must be a letter then up to 31 letters, digits, _ or -", r)
			}
			if strings.HasPrefix(strings.ToUpper(r), "CO-") {
				return Errorf(Invalid, "ref %q: must not start with CO-, which reads as a card key", r)
			}
			if refs[r] {
				return Errorf(Invalid, "ref %q is used twice", r)
			}
			refs[r] = true
		}
		for _, c := range t.Children {
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range roots {
		if err := walk(root); err != nil {
			return nil, err
		}
	}
	return refs, nil
}

// ResolveRefs replaces each entry of deps naming a ref already filed with that card's key; one
// naming a ref declared but not yet filed is invalid.
func ResolveRefs(deps []string, refs map[string]bool, filed map[string]string) ([]string, error) {
	out := make([]string, len(deps))
	for i, d := range deps {
		r := strings.TrimSpace(d)
		switch key, ok := filed[r]; {
		case ok:
			out[i] = key
		case refs[r]:
			return nil, Errorf(Invalid, "depends_on %q names a card filed later in this call; list it first", r)
		default:
			out[i] = d
		}
	}
	return out, nil
}

// ValidateTree checks the fields of every card in the tree and that each child may sit
// beneath its parent.
func ValidateTree(t NewTree) error {
	if err := ValidateFields(t.Type, t.Subject, t.Summary, t.AC); err != nil {
		return err
	}
	if _, _, err := CheckAssign(t.Agent, t.Model); err != nil {
		return err
	}
	if _, err := CheckSteps(t.Steps, "steps"); err != nil {
		return err
	}
	if err := CheckRoutine(t.Type, t.Routine); err != nil {
		return err
	}
	for _, c := range t.Children {
		if why := Placement(c.Type, &t.Type); why != "" {
			return Errorf(Invalid, "%q: %s", strings.TrimSpace(c.Subject), why)
		}
		if err := ValidateTree(c); err != nil {
			return err
		}
	}
	return nil
}
