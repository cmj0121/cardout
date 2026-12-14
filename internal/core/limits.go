// The limits on card and repository text.

package core

// Text limits, in runes after trimming surrounding whitespace.
const (
	MaxRepoName  = 200
	MaxToken     = 1000
	MaxSubject   = 200
	MaxSummary   = 20000
	MaxQuery     = 200
	MaxACItems   = 100
	MaxACItem    = 1000
	MaxEventText = 20000 // comment, close and unblock reasons
	MaxAgentName = 100   // empty -> Invalid
	MaxBranch    = 200
	MaxPR        = 2000
	MaxCardAgent = 40  // a card's agent name prefix
	MaxModel     = 100 // a card's model
	MaxDepends   = 50  // keys in a card's dependsOn
	MaxTouched   = 100 // keys in a card list's touched filter
)
