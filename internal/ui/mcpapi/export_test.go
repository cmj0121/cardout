// Bridges to the package's internals for its external tests.

package mcpapi

import (
	"testing"
	"time"
)

// MaxBody is the cap on one MCP request body.
const MaxBody = mcpMaxBody

// ReadTools are the tools a read-only agent token may call.
var ReadTools = readTools

// The tools' answers the tests decode.
type (
	CardsOut        = cardsOut
	PickOut         = pickOut
	CardListOut     = cardListOut
	SkillVersionOut = skillVersionOut
	SkillInstallOut = skillInstallOut
	RepoSyncOut     = repoSyncOut
	RepoRulesOut    = repoRulesOut
)

// ListCursor is a card_list cursor continuing repo after the store cursor at.
func ListCursor(repo, at string) string { return encodeListCursor(repo, at) }

// FastWait makes card_wait re-read the store every millisecond for the test, changes or not.
func FastWait(t *testing.T) { fastWait(t) }

// WaitEvery sets card_wait's minimum interval and fallback tick for the test.
func WaitEvery(t *testing.T, minInterval, fallback time.Duration) {
	waitEvery(t, minInterval, fallback)
}

// SetMaxWaiters caps the card_wait calls in progress server-wide for the test.
func SetMaxWaiters(t *testing.T, n int64) {
	old := maxWaiters
	maxWaiters = n
	t.Cleanup(func() { maxWaiters = old })
}
