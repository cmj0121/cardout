// The card hierarchy: which type may sit beneath which.

package core

import "fmt"

// Types are the card types, from the top of the hierarchy down.
var Types = []string{"epic", "story", "task", "bug"}

// Level is a card type's depth in the hierarchy: epic 0, story 1, task and bug 2.
func Level(typ string) int {
	switch typ {
	case "epic":
		return 0
	case "story":
		return 1
	}
	return 2
}

// atLevel is the card type a card shifted to level l takes: a bug stays a bug at the lowest
// level, any other card there is a task.
func atLevel(l int, typ string) string {
	switch l {
	case 0:
		return "epic"
	case 1:
		return "story"
	}
	if typ == "bug" {
		return "bug"
	}
	return "task"
}

// IsGoal reports whether c is an epic or story.
func IsGoal(c Card) bool { return c.Type == "epic" || c.Type == "story" }

// Placement says why a card of type typ may not sit beneath a parent of type parentType (nil at
// the top level), or "" when it may: an epic sits only at the top level, a story beneath an epic
// or at the top level, a task or bug beneath a story or at the top level.
func Placement(typ string, parentType *string) string {
	if parentType == nil {
		return ""
	}
	switch {
	case typ == "epic":
		return "an epic must be top-level, not beneath " + Article(*parentType)
	case typ == "story" && *parentType != "epic":
		return "a story can sit only beneath an epic, not beneath " + Article(*parentType)
	case typ != "story" && *parentType != "story":
		return fmt.Sprintf("a %s can sit only beneath a story, not beneath %s", typ, Article(*parentType))
	}
	return ""
}

// Article prefixes a card type with its indefinite article.
func Article(typ string) string {
	if typ == "epic" {
		return "an epic"
	}
	return "a " + typ
}

// CheckPlacement rejects a card of type typ beneath a parent of type parentType (nil at the top
// level) that the hierarchy does not allow.
func CheckPlacement(typ string, parentType *string) error {
	if why := Placement(typ, parentType); why != "" {
		return Errorf(Invalid, "%s", why)
	}
	return nil
}

// CheckParentOpen rejects filing a card under a parent stored as closed.
func CheckParentOpen(p Card) error {
	if p.Status == "closed" && !p.Derived {
		return Errorf(Forbidden, "parent %s is closed", p.Key)
	}
	return nil
}
