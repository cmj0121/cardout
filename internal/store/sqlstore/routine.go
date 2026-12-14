// Routine cards: starting a merged or closed one over as a new round.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/cmj0121/cardout/internal/core"
)

// A routine task is worked over and over: each time a round of it ends, it starts over from
// initial on the same card, its activity kept, and waits for a human to queue the next round.
// A round ends when the merge check lands it, or at its pass when it has neither a branch nor a
// pull request. Closing it drops the routine. No card may depend on or stack on one, as it never stays done.

// routineText is the edit event of a change to whether a card is routine.
func routineText(routine bool) string {
	if routine {
		return "Marked routine"
	}
	return "Unmarked routine"
}

// resetRound are the assignments that clear what one round of a routine task left behind and
// count the round.
const resetRound = ", branch = NULL, pr = NULL, verify_failures = 0, review_rounds = 0, verify_base = NULL, stacked_on = NULL, round = round + 1" +
	resetMerge + dropPick

// reinitRoutine ends the round of routine task c: back to initial with the round's branch, pull
// request, pass and counters cleared and its round counted, logging a reinit event saying why.
func (s *SQL) reinitRoutine(ctx context.Context, tx *sql.Tx, c core.Card, why string, by core.Actor) error {
	text := fmt.Sprintf("%s; round %d done, back to initial for the next one", why, c.Round+1)
	_, err := s.setStatus(ctx, tx, c, "initial", "reinit", text, by, resetRound)
	return err
}
