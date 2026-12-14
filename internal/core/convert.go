// Converting a card to another type: the modes, the plan and its checks.

package core

import (
	"slices"
	"strings"
)

// Convert modes: how ConvertCard reshapes the cards beneath a card whose type changes level.
const (
	ModeDemote  = "demote"  // lower: each card beneath goes one level down
	ModeDetach  = "detach"  // either way: the cards beneath move to the card's parent
	ModeWrap    = "wrap"    // higher: a new card of the next level holds the cards beneath
	ModePromote = "promote" // higher: each card beneath goes one level up
)

// Convert asks ConvertCard for a card's new type, the mode that reshapes the cards beneath it
// ("" when it has none, or for task <-> bug) and whether only to report the changes.
type Convert struct {
	Type   string `json:"type"`
	Mode   string `json:"mode"`
	DryRun bool   `json:"dryRun"`
}

// Conversion is what ConvertCard changed, or would change in a dry run.
type Conversion struct {
	Key     string       `json:"key"`
	Repo    string       `json:"repo"`
	Type    string       `json:"type"`
	Mode    string       `json:"mode"`
	DryRun  bool         `json:"dryRun"`
	Changes []CardChange `json:"changes"` // in board order, never nil
}

// CardChange is one card whose type, parent or status a conversion changes; the status is the
// one the board shows, derived for an epic or story. A card the conversion creates (wrap) has
// Created set and no From values; in a dry run its Key is the key it would get.
type CardChange struct {
	Key        string  `json:"key"`
	Subject    string  `json:"subject"`
	Created    bool    `json:"created"`
	FromType   string  `json:"fromType"`
	ToType     string  `json:"toType"`
	FromParent *string `json:"fromParent"`
	ToParent   *string `json:"toParent"`
	FromStatus string  `json:"fromStatus"`
	ToStatus   string  `json:"toStatus"`
}

// convertModes are the modes that fit turning a card of type from into one of type to.
func convertModes(from, to string) []string {
	switch {
	case Level(to) > Level(from):
		return []string{ModeDemote, ModeDetach}
	case Level(to) < Level(from):
		return []string{ModeWrap, ModePromote, ModeDetach}
	}
	return nil
}

// ConversionPlan is a planned conversion: every card's type and parent afterwards, for the card
// converted and the cards beneath it, and the card a wrap creates.
type ConversionPlan struct {
	Root    Card
	In      Convert
	Subtree []string        // root first, then every card beneath it, each after its parent
	Cards   map[string]Card // every card of the repository, before
	Types   map[string]string
	Parents map[string]*string
	Wrap    string // the type of the card a wrap creates; "" for none
}

// WrapKey stands for the card a wrap creates until it has a key.
const WrapKey = "\x00wrap"

// PlanConversion works out every card's type and parent after converting c as in says, from
// the cards of its repository, and rejects a conversion that a card beneath c blocks, that
// in.Mode does not fit or whose result the hierarchy does not allow.
func PlanConversion(c Card, in Convert, cards []Card) (*ConversionPlan, error) {
	v := &ConversionPlan{Root: c, In: in, Cards: map[string]Card{}, Types: map[string]string{}, Parents: map[string]*string{}}
	kids := map[string][]string{}
	for _, d := range cards {
		v.Cards[d.Key] = d
		if d.Parent != nil {
			kids[*d.Parent] = append(kids[*d.Parent], d.Key)
		}
	}
	v.Subtree = []string{c.Key}
	for i := 0; i < len(v.Subtree); i++ {
		v.Subtree = append(v.Subtree, kids[v.Subtree[i]]...)
	}
	var busy []string
	for _, k := range v.Subtree {
		d := v.Cards[k]
		v.Types[k], v.Parents[k] = d.Type, d.Parent
		if d.Pick != nil || d.Status == "processing" || d.Status == "verifying" || d.Status == "merged" {
			busy = append(busy, k)
		}
	}
	if len(busy) > 0 {
		return nil, Errorf(Forbidden, "cannot convert %s while these cards are picked, processing, verifying or merged: %s",
			c.Key, strings.Join(busy, ", "))
	}
	modes := convertModes(c.Type, in.Type)
	switch {
	case in.Mode == "" && len(kids[c.Key]) > 0 && len(modes) > 0:
		return nil, Errorf(Invalid, "%s has cards beneath it: give a mode, one of %s", c.Key, strings.Join(modes, ", "))
	case in.Mode != "" && len(modes) == 0:
		return nil, Errorf(Invalid, "turning %s into %s takes no mode", Article(c.Type), Article(in.Type))
	case in.Mode != "" && !slices.Contains(modes, in.Mode):
		return nil, Errorf(Invalid, "mode %s does not fit turning %s into %s: use one of %s",
			in.Mode, Article(c.Type), Article(in.Type), strings.Join(modes, ", "))
	}
	v.Types[c.Key] = in.Type
	v.Parents[c.Key] = v.legalAncestor(in.Type, c.Parent, c.Parent)
	switch in.Mode {
	case ModeDetach:
		for _, k := range kids[c.Key] {
			v.Parents[k] = v.legalAncestor(v.Cards[k].Type, c.Parent, &c.Key)
		}
	case ModeWrap:
		if len(kids[c.Key]) > 0 {
			v.Wrap = atLevel(Level(in.Type)+1, "")
			for _, k := range kids[c.Key] {
				v.Parents[k] = new(WrapKey)
			}
		}
	case ModeDemote, ModePromote:
		shift := 1
		if in.Mode == ModePromote {
			shift = -1
		}
		for _, k := range v.Subtree[1:] {
			t := v.Cards[k].Type
			if l := Level(t) + shift; l >= 0 && l <= 2 {
				t = atLevel(l, t)
			}
			v.Types[k] = t
			p := v.Cards[k].Parent
			for Placement(t, new(v.typeOf(*p))) != "" && *p != c.Key {
				p = v.Parents[*p]
			}
			v.Parents[k] = p
		}
	}
	return v, v.check()
}

// typeOf is key's type after the conversion.
func (v *ConversionPlan) typeOf(key string) string {
	if key == WrapKey {
		return v.Wrap
	}
	if t, ok := v.Types[key]; ok {
		return t
	}
	return v.Cards[key].Type
}

// legalAncestor is the first of start and the cards above it that a card of type typ may sit
// beneath, nil (the top level) when there is none. A closed card qualifies only when it is
// current, the card's parent already: nothing new is filed beneath a closed card.
func (v *ConversionPlan) legalAncestor(typ string, start, current *string) *string {
	for p := start; p != nil; p = v.Cards[*p].Parent {
		pc := v.Cards[*p]
		if Placement(typ, &pc.Type) == "" && (EqualPtr(p, current) || pc.Status != "closed" || pc.Derived) {
			return p
		}
	}
	return nil
}

// check rejects a planned conversion that leaves a card it changed, or a card beneath one,
// where the hierarchy does not allow it.
func (v *ConversionPlan) check() error {
	for _, k := range v.Subtree {
		d := v.Cards[k]
		p := v.Parents[k]
		if p == nil {
			continue
		}
		moved := v.Types[k] != d.Type || !EqualPtr(p, d.Parent) || v.typeOf(*p) != v.Cards[*p].Type
		if why := Placement(v.Types[k], new(v.typeOf(*p))); moved && why != "" {
			return Errorf(Invalid, "converting %s to %s with mode %q leaves %s where it may not sit: %s",
				v.Root.Key, Article(v.In.Type), v.In.Mode, k, why)
		}
	}
	return nil
}
