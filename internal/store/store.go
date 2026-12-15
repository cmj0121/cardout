// Package store says what cardout's persistence offers: one small interface per aggregate, the
// Store that composes them, and the context helpers that scope a request. The SQL implementation
// is in sqlstore.
package store

import (
	"context"
	"io"
)

// Store is everything the persistence offers, for the callers that need all of it: the server's
// wiring and the decorators around a whole store. Anything else takes the interfaces it uses.
type Store interface {
	Repos
	CardReader
	CardWriter
	Holder
	Rules
	Merges
	Issues
	IssueSync
	RunReports
	Accounts
	Users
	Admin
	Workspaces
	Members
	Grants
	AgentTokens
	Plans
	Installations
	Webhooks
	Audit
	BoardFiles
	Health
	io.Closer
}

// Health is the store's readiness.
type Health interface {
	// Ready reports whether the database answers and its schema is the one this binary embeds.
	Ready(ctx context.Context) error
}
