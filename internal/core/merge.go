// The merge check: what it scans, what it reports and which cards may merge.

package core

import "slices"

// MergeScan is one server-side merge check of a repo's due cards.
type MergeScan struct {
	Landed  []Landing         // cards whose trailer was found
	Checked []string          // due card keys checked; those not landed count a check
	Notes   map[string]string // key -> text appended to its not-landed check event
}

// Landing is a card whose trailer was found scanning from Base, its verify base at scan time (nil = none).
type Landing struct {
	Key  string
	Base *string
}

// MergeResult is what one merge check did to each card it looked at.
type MergeResult struct {
	Merged  []string `json:"merged"`  // landed → merged
	Counted []string `json:"counted"` // not landed, count+1, next due set
	Blocked []string `json:"blocked"` // count reached the limit
	Skipped []string `json:"skipped"` // closed, blocked, merged, unknown, not due, epic/story, waiting on its base
	// Restarted are passed cards stacked on a card that merged: their merge checks start over.
	Restarted []string `json:"restarted"`
}

// Mergeable reports whether c may merge on a landing: a passed verifying card with strict, any
// open card without, and in both a card blocked on a rules change.
func Mergeable(c Card, strict bool) bool {
	if c.Routine && (c.Status == "initial" || c.Status == "queued") {
		return false
	}
	if c.Status == "blocked" {
		return c.BlockCause != nil && *c.BlockCause == BlockRulesChange
	}
	if strict {
		return c.Status == "verifying" && c.PassedAt != nil
	}
	return slices.Contains(OpenStatuses, c.Status)
}
