// Routine tasks: which cards may be one.

package core

// A routine task is worked over and over: each time a round of it ends it starts over from
// initial on the same card.

// CheckRoutine rejects marking a card of type typ routine unless it is a task.
func CheckRoutine(typ string, routine bool) error {
	if routine && typ != "task" {
		return Errorf(Invalid, "only a task can be routine, not %s", Article(typ))
	}
	return nil
}
