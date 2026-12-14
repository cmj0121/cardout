package sqlstore

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestDollarRebind(t *testing.T) {
	cases := []struct {
		name, in, want string
		err            error
	}{
		{"none", "SELECT 1", "SELECT 1", nil},
		{"bare", "UPDATE t SET a = ? WHERE b = ? AND c <> ?", "UPDATE t SET a = $1 WHERE b = $2 AND c <> $3", nil},
		{"numbered", "UPDATE t SET a = ?1, b = ?2 WHERE c = ?10", "UPDATE t SET a = $1, b = $2 WHERE c = $10", nil},
		{"repeated", "SET a = ?3, b = ?3, c = ?1 WHERE d = ?2", "SET a = $3, b = $3, c = $1 WHERE d = $2", nil},
		{"quoted", "SELECT '?', 'a?1' FROM t WHERE x = ? AND y = 'it''s ?'", "SELECT '?', 'a?1' FROM t WHERE x = $1 AND y = 'it''s ?'", nil},
		{"json path", "WHERE json_extract(r, '$.v') = ?", "WHERE json_extract(r, '$.v') = $1", nil},
		{"mixed", "SET a = ?1 WHERE b = ?", "", errMixedPlaceholders},
		{"mixed bare first", "SET a = ? WHERE b = ?2", "", errMixedPlaceholders},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := dollarRebind(c.in)
			if !errors.Is(err, c.err) || got != c.want {
				t.Fatalf("dollarRebind(%q) = %q, %v; want %q, %v", c.in, got, err, c.want, c.err)
			}
		})
	}
}

func TestSQLiteRebindIsIdentity(t *testing.T) {
	q := "UPDATE t SET a = ?1 WHERE b = ? AND c = '?'"
	if got := (sqliteDialect{}).rebind(q); got != q {
		t.Fatalf("rebind = %q", got)
	}
}

func TestPostgresRebind(t *testing.T) {
	if got := (postgresDialect{}).rebind("SET a = ?2 WHERE b = ?1"); got != "SET a = $2 WHERE b = $1" {
		t.Fatalf("rebind = %q", got)
	}
	mixed := "SET a = ?1 WHERE b = ?"
	if got := (postgresDialect{}).rebind(mixed); got != mixed {
		t.Fatalf("rebind of a mixed query = %q, want it unchanged", got)
	}
}

func TestCardLock(t *testing.T) {
	cases := map[string]string{
		"CO-0000000A-12": "0000000A",
		"CO-0000000A-":   "0000000A",
		"CO-bad-1":       "CO-bad-1",
		"0000000A-1":     "0000000A-1",
		"":               "",
	}
	for key, want := range cases {
		if got := cardLock(key); got != want {
			t.Errorf("cardLock(%q) = %q, want %q", key, got, want)
		}
	}
}

// What the PostgreSQL dialect answers without a database.
func TestPostgresDialect(t *testing.T) {
	var d dialect = postgresDialect{}
	if d.name() != "postgres" || d.goose() != goose.DialectPostgres || d.collate() != ` COLLATE "C"` {
		t.Errorf("dialect = %s, %s, %q", d.name(), d.goose(), d.collate())
	}
	if got := d.rebind("a = ? AND b = ?"); got != "a = $1 AND b = $2" {
		t.Errorf("rebind = %q", got)
	}
	if mixed := "a = ?1 AND b = ?"; d.rebind(mixed) != mixed {
		t.Error("a query mixing placeholders must come back unchanged")
	}
	if q := d.publicReposSQL(); !strings.Contains(q, "rr.rules::jsonb ->> 'visibility'") {
		t.Errorf("publicReposSQL = %s", q)
	}
	if opts, err := d.gooseOptions(); err != nil || len(opts) != 2 {
		t.Errorf("gooseOptions = %d options, %v", len(opts), err)
	}
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "pool.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer closeQuietly(db)
	d.pool(db)
	if n := db.Stats().MaxOpenConnections; n != 10 {
		t.Errorf("pool allows %d connections, want 10", n)
	}
}
