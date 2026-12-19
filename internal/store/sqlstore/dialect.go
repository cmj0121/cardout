// What differs between SQLite and PostgreSQL: placeholders, locks, pools and migrations.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// dialect holds what differs between the SQL databases the store runs on.
type dialect interface {
	name() string // also the migrations subdirectory
	goose() goose.Dialect
	rebind(q string) string
	publicReposSQL() string
	collate() string // appended to repo-name sort keys so they sort in byte order
	lock(ctx context.Context, tx *sql.Tx, key string) error
	pool(db *sql.DB, p poolConfig)
	gooseOptions() ([]goose.ProviderOption, error)
}

type sqliteDialect struct{}

func (sqliteDialect) name() string           { return "sqlite" }
func (sqliteDialect) goose() goose.Dialect   { return goose.DialectSQLite3 }
func (sqliteDialect) rebind(q string) string { return q }
func (sqliteDialect) collate() string        { return "" }

func (sqliteDialect) publicReposSQL() string {
	return "SELECT " + repoCols + " FROM repos r JOIN repo_rules rr ON rr.repo = r.hash WHERE json_extract(rr.rules, '$.visibility') = 'public' AND r.review = 'approved'"
}

// lock is a no-op: one connection and _txlock=immediate already serialize every write.
func (sqliteDialect) lock(context.Context, *sql.Tx, string) error { return nil }

// pool keeps a single connection whatever p asks for, so every write() is serialized,
// which is what keeps the no-op lock() valid.
func (sqliteDialect) pool(db *sql.DB, _ poolConfig) { db.SetMaxOpenConns(1) }

// gooseOptions registers the migrations SQLite runs in Go.
func (sqliteDialect) gooseOptions() ([]goose.ProviderOption, error) {
	return []goose.ProviderOption{goose.WithGoMigrations(sqliteMigrations()...)}, nil
}

type postgresDialect struct{}

func (postgresDialect) name() string         { return "postgres" }
func (postgresDialect) goose() goose.Dialect { return goose.DialectPostgres }
func (postgresDialect) collate() string      { return ` COLLATE "C"` }

// rebind never panics: a query mixing ? and ?N is returned unchanged, so PostgreSQL
// rejects it with an ordinary syntax error instead of the process going down.
func (postgresDialect) rebind(q string) string {
	out, err := dollarRebind(q)
	if err != nil {
		return q
	}
	return out
}

func (postgresDialect) publicReposSQL() string {
	return "SELECT " + repoCols + " FROM repos r JOIN repo_rules rr ON rr.repo = r.hash WHERE (rr.rules::jsonb ->> 'visibility') = 'public' AND r.review = 'approved'"
}

// lockTimeout bounds every lock wait of a postgres write transaction; write()
// answers Busy when it runs out.
var lockTimeout = 30 * time.Second

// lock takes a transaction-scoped advisory lock on key, released at commit or
// rollback, waiting at most lockTimeout for it and for any later lock in the tx.
func (postgresDialect) lock(ctx context.Context, tx *sql.Tx, key string) error {
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("SET LOCAL lock_timeout = %d", lockTimeout.Milliseconds())); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", key)
	return err
}

// pool sizes the pool as p says; a connection idle for five minutes is closed whatever
// its lifetime allows.
func (postgresDialect) pool(db *sql.DB, p poolConfig) {
	db.SetMaxOpenConns(p.maxOpen)
	db.SetMaxIdleConns(p.maxIdle)
	db.SetConnMaxLifetime(p.lifetime)
	db.SetConnMaxIdleTime(5 * time.Minute)
}

// gooseOptions holds a session lock while migrating, so two instances starting
// together never race the migrations, and registers the migrations PostgreSQL runs in Go.
func (postgresDialect) gooseOptions() ([]goose.ProviderOption, error) {
	l, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, err
	}
	return []goose.ProviderOption{goose.WithSessionLocker(l), goose.WithGoMigrations(goalsMigration(postgresDialect{}))}, nil
}

var errMixedPlaceholders = errors.New("query mixes ? and ?N placeholders")

// dollarRebind rewrites ? and ?N placeholders to $n: ?N keeps its number and each bare ?
// takes the next one. A ? inside a single-quoted literal is left alone.
func dollarRebind(q string) (string, error) {
	var b strings.Builder
	b.Grow(len(q) + 8)
	quoted, bare, numbered, n := false, false, false, 0
	for i := 0; i < len(q); i++ {
		c := q[i]
		if c == '\'' {
			quoted = !quoted
		}
		if c != '?' || quoted {
			b.WriteByte(c)
			continue
		}
		j := i + 1
		for j < len(q) && q[j] >= '0' && q[j] <= '9' {
			j++
		}
		b.WriteByte('$')
		if j > i+1 {
			numbered = true
			b.WriteString(q[i+1 : j])
			i = j - 1
		} else {
			bare = true
			n++
			b.WriteString(strconv.Itoa(n))
		}
		if bare && numbered {
			return "", errMixedPlaceholders
		}
	}
	return b.String(), nil
}
