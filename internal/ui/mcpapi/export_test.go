// Bridges to the package's internals for its external tests.

package mcpapi

import "testing"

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

// FastWait makes card_wait poll every millisecond for the test.
func FastWait(t *testing.T) { fastWait(t) }

// SetMaxWaiters caps the card_wait calls in progress server-wide for the test.
func SetMaxWaiters(t *testing.T, n int64) {
	old := maxWaiters
	maxWaiters = n
	t.Cleanup(func() { maxWaiters = old })
}
