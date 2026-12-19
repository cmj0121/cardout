// The options and the database Config a store is opened with.

package sqlstore

import (
	"io"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/secret"
)

// Option changes how Open builds a store.
type Option func(*SQL)

// WithClock replaces the clock used for event and card timestamps.
func WithClock(now func() time.Time) Option {
	return func(s *SQL) { s.now = now }
}

// WithSecret sets the box that seals repository tokens.
func WithSecret(box *secret.Box) Option {
	return func(s *SQL) { s.box = box }
}

// WithGitHosts sets the hosts a repository URL may name while the server has more than one
// workspace, or for a repo outside the default one; empty keeps DefaultGitHosts.
func WithGitHosts(hosts []string) Option {
	return func(s *SQL) {
		s.gitHosts = nil
		for _, h := range hosts {
			if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
				s.gitHosts = append(s.gitHosts, h)
			}
		}
	}
}

// WithGraceDays sets how many days a workspace over its plan stays writable before it turns
// read only; 0 turns it read only at once. The default is DefaultGraceDays.
func WithGraceDays(days int) Option {
	return func(s *SQL) { s.grace = time.Duration(max(days, 0)) * 24 * time.Hour }
}

// WithReadOnlyHook makes fn run with a workspace's slug each time a write moves it into read
// only, after that write commits; fn must not block.
func WithReadOnlyHook(fn func(slug string)) Option {
	return func(s *SQL) { s.readOnlyHook = fn }
}

// WithLogger sets where the store logs the failures it survives; the default discards them.
func WithLogger(logger zerolog.Logger) Option {
	return func(s *SQL) { s.logger = logger }
}

// The PostgreSQL connection pool a store opens with unless WithPool says otherwise.
const (
	DefaultMaxOpen      = 10
	DefaultMaxIdle      = 5
	DefaultConnLifetime = 30 * time.Minute
)

// poolConfig sizes the connection pool; see WithPool.
type poolConfig struct {
	maxOpen, maxIdle int
	lifetime         time.Duration
}

// WithPool sets the PostgreSQL connection pool: at most maxOpen connections, maxIdle of them
// kept idle, each closed once it is lifetime old (0 = never). A maxOpen below 1 is
// DefaultMaxOpen, maxIdle is held between 0 and maxOpen, and a negative lifetime is
// DefaultConnLifetime, so the pool is never left unlimited by a bad value. SQLite ignores it
// and keeps its single connection.
func WithPool(maxOpen, maxIdle int, lifetime time.Duration) Option {
	if maxOpen < 1 {
		maxOpen = DefaultMaxOpen
	}
	maxIdle = min(max(maxIdle, 0), maxOpen)
	if lifetime < 0 {
		lifetime = DefaultConnLifetime
	}
	return func(s *SQL) { s.pool = poolConfig{maxOpen: maxOpen, maxIdle: maxIdle, lifetime: lifetime} }
}

// WithRand replaces the random source of generated repo hashes.
func WithRand(r io.Reader) Option {
	return func(s *SQL) { s.rand = r }
}

// Config names the database to open.
type Config struct {
	Driver string // "sqlite" or "postgres"
	DSN    string // for sqlite, the database file path; for postgres, a connection URL
}

// WithoutMigrate makes Open check the schema instead of migrating it: a database with no
// schema, or at any version but the latest this binary embeds, is refused and left as it is,
// and a SQLite file that does not exist is refused without being created.
func WithoutMigrate() Option {
	return func(s *SQL) { s.noMigrate = true }
}

// WithLeaderFence makes this store the leader's: on PostgreSQL, Open bumps the leader epoch
// in leader_fence, and every write checks that it is still the latest, failing with Busy
// once another process has bumped it. Only a caller holding the leader lock passes it, and
// only after taking the lock. A SQLite file lock cannot be lost, so SQLite ignores it.
func WithLeaderFence() Option {
	return func(s *SQL) { s.fence = true }
}
