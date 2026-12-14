// Why a card is blocked: the causes and who may give them.

package core

import (
	"slices"
	"strings"
)

// Block causes: why a card entered blocked, stored while it stays blocked.
const (
	BlockRetryLimit  = "retry_limit"  // verification failed blocked.max_retries times
	BlockMergeLimit  = "merge_limit"  // not landed after merge_check.limit merge checks
	BlockReviewLimit = "review_limit" // changes requested blocked.max_review_rounds times
	BlockMissingAC   = "missing_ac"   // picked without acceptance criteria under on_missing_ac
	BlockBaseClosed  = "base_closed"  // the card it is stacked on was closed before its trailer was seen landing
	BlockUnknown     = "unknown"      // any other way into blocked

	BlockQuestion    = "question"     // an agent needs a human to answer a question
	BlockProposal    = "proposal"     // an agent proposes work for a human to settle
	BlockGaps        = "gaps"         // a goal verification found unmet criteria
	BlockAgentFailed = "agent_failed" // an agent could not finish the work
	BlockRulesChange = "rules_change" // the work changes .cardout.yaml and waits on a human's review
)

// BlockCauses are every cause a blocked card may carry.
var BlockCauses = []string{BlockRetryLimit, BlockMergeLimit, BlockReviewLimit, BlockMissingAC, BlockBaseClosed, BlockUnknown,
	BlockQuestion, BlockProposal, BlockGaps, BlockAgentFailed, BlockRulesChange}

// AgentBlockCauses are the causes an agent may give when it blocks a card it holds; the other
// causes are the server's own.
var AgentBlockCauses = []string{BlockQuestion, BlockProposal, BlockGaps, BlockAgentFailed, BlockRulesChange}

// AgentBlockCause is the cause an agent blocks a card with: "" reads as BlockUnknown, and
// anything but one of AgentBlockCauses is Invalid.
func AgentBlockCause(cause string) (string, error) {
	if cause == "" {
		return BlockUnknown, nil
	}
	if !slices.Contains(AgentBlockCauses, cause) {
		return "", Errorf(Invalid, "cause must be one of %s", strings.Join(AgentBlockCauses, ", "))
	}
	return cause, nil
}

// CheckBlockCause returns the cause a card is imported with: a blocked card keeps a known cause
// or, from a file written before causes were exported, gets BlockUnknown; any other card has none.
func CheckBlockCause(key, status string, cause *string) (*string, error) {
	if status != "blocked" {
		return nil, nil
	}
	if cause == nil {
		return new(BlockUnknown), nil
	}
	if !slices.Contains(BlockCauses, *cause) {
		return nil, Errorf(Invalid, "card %s has block cause %s", key, *cause)
	}
	return cause, nil
}
