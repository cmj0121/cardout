// Package sqlstore is the store kept in a SQL database, SQLite or PostgreSQL: every query, the
// transactions they run in, the schema migrations and the leader lock.
package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
)

// SQL is the Store backed by a SQL database; d holds what differs between databases.
type SQL struct {
	db         *sql.DB
	d          dialect
	migrations *goose.Provider
	now        func() time.Time
	box        *secret.Box    // nil: tokens cannot be stored or read
	rand       io.Reader      // source of generated repo hashes
	gitHosts   []string       // hosts a repo may use once workspaces are shared; nil = DefaultGitHosts
	single     bool           // the database holds only the default workspace (SQLite)
	grace      time.Duration  // how long a workspace over its plan stays writable; see WithGraceDays
	logger     zerolog.Logger // warnings the store survives, such as a token use it could not note
	noMigrate  bool           // Open checks the schema version instead of migrating; see WithoutMigrate
	fence      bool           // Open takes a new leader epoch and every write checks it; see WithLeaderFence
	pool       poolConfig     // the PostgreSQL connection pool; see WithPool
	epoch      int64          // the leader epoch Open took; 0 when writes are not fenced

	readOnlyHook func(slug string)    // see WithReadOnlyHook; nil for none
	movesMu      sync.Mutex           // guards moves
	moves        map[*sql.Tx][]string // the workspaces a write in progress moved into read only
}

var _ store.Store = (*SQL)(nil)

// SchemaVersion returns the latest applied migration version.
func (s *SQL) SchemaVersion(ctx context.Context) (int64, error) {
	return s.migrations.GetDBVersion(ctx)
}

// Ready pings the database and checks its schema version is the latest embedded
// migration: one binary version per database, so a differing schema is not ready.
func (s *SQL) Ready(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping: %w", err)
	}
	have, err := s.SchemaVersion(ctx)
	if err != nil {
		return fmt.Errorf("schema version: %w", err)
	}
	src := s.migrations.ListSources()
	want := src[len(src)-1].Version
	if have != want {
		return fmt.Errorf("schema version %d, binary expects %d", have, want)
	}
	return nil
}

// Close closes the database; the store answers errors afterwards.
func (s *SQL) Close() error { return s.db.Close() }
