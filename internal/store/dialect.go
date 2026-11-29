package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/pressly/goose/v3"
)

// dialect holds what differs between the SQL databases the store runs on.
type dialect interface {
	name() string // also the migrations subdirectory
	goose() goose.Dialect
	rebind(q string) string
	publicReposSQL() string
	collate() string // appended to repo-name sort keys so they sort in byte order
	lock(ctx context.Context, tx *sql.Tx, key string) error
	pool(db *sql.DB)
}

type sqliteDialect struct{}

func (sqliteDialect) name() string           { return "sqlite" }
func (sqliteDialect) goose() goose.Dialect   { return goose.DialectSQLite3 }
func (sqliteDialect) rebind(q string) string { return q }
func (sqliteDialect) collate() string        { return "" }

func (sqliteDialect) publicReposSQL() string {
	return "SELECT " + repoCols + " FROM repos r JOIN repo_rules rr ON rr.repo = r.hash WHERE json_extract(rr.rules, '$.visibility') = 'public'"
}

// lock is a no-op: one connection and _txlock=immediate already serialize every write.
func (sqliteDialect) lock(context.Context, *sql.Tx, string) error { return nil }

// pool keeps a single connection so every write() is serialized, which is what
// keeps the no-op lock() valid.
func (sqliteDialect) pool(db *sql.DB) { db.SetMaxOpenConns(1) }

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
