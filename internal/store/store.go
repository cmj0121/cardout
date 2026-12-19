// Package store says what cardout's persistence offers: one small interface per aggregate, the
// Store that composes them, and the context helpers that scope a request. The SQL implementation
// is in sqlstore.
package store

import (
	"context"
	"database/sql"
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
	Usage
	io.Closer
}

// Health is the store's readiness.
type Health interface {
	// Ready reports whether the database answers and its schema is the one this binary embeds.
	Ready(ctx context.Context) error
}

// Usage is what the metrics read of the database.
type Usage interface {
	// Stats is the state of the connection pool the store's queries run on.
	Stats() sql.DBStats
	// TableRows estimates how many rows the tables that only grow hold, by table name:
	// audit_log and activity. A table it cannot size yet is left out. It never scans a table.
	TableRows(ctx context.Context) (map[string]int64, error)
}
