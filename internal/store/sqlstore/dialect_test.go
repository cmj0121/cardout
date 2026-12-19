package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	d.pool(db, poolConfig{maxOpen: 10, maxIdle: 5, lifetime: 30 * time.Minute})
	if n := db.Stats().MaxOpenConnections; n != 10 {
		t.Errorf("pool allows %d connections, want 10", n)
	}
}

// The PostgreSQL pool follows its config: the open limit, how many connections stay idle and
// how long one lives. database/sql shows the last two only through what it closes.
func TestPostgresPoolFollowsConfig(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "pool.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer closeQuietly(db)
	ctx := context.Background()
	hold := func(n int) {
		t.Helper()
		conns := make([]*sql.Conn, n)
		for i := range conns {
			c, err := db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			conns[i] = c
		}
		for _, c := range conns {
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}

	postgresDialect{}.pool(db, poolConfig{maxOpen: 3, maxIdle: 1})
	hold(3)
	if st := db.Stats(); st.MaxOpenConnections != 3 || st.Idle != 1 || st.MaxIdleClosed != 2 || st.MaxLifetimeClosed != 0 {
		t.Fatalf("stats = %+v, want 3 open at most, 1 idle, 2 closed as idle", st)
	}

	postgresDialect{}.pool(db, poolConfig{maxOpen: 3, maxIdle: 1, lifetime: time.Millisecond})
	time.Sleep(20 * time.Millisecond)
	hold(1)
	if st := db.Stats(); st.MaxLifetimeClosed == 0 {
		t.Fatalf("stats = %+v, want the connection past its lifetime closed", st)
	}
}

// Open applies WithPool on PostgreSQL and the defaults without it; SQLite keeps one connection.
func TestOpenAppliesPool(t *testing.T) {
	want := map[bool][2]int{false: {3, DefaultMaxOpen}, true: {1, 1}}[backend == "sqlite"]
	s := openStore(t, WithPool(3, 2, time.Minute))
	if s.pool != (poolConfig{maxOpen: 3, maxIdle: 2, lifetime: time.Minute}) {
		t.Fatalf("pool = %+v", s.pool)
	}
	if n := s.db.Stats().MaxOpenConnections; n != want[0] {
		t.Errorf("WithPool(3, ...) on %s allows %d connections, want %d", backend, n, want[0])
	}
	s = openStore(t)
	if s.pool != (poolConfig{maxOpen: 10, maxIdle: 5, lifetime: 30 * time.Minute}) {
		t.Fatalf("default pool = %+v", s.pool)
	}
	if n := s.db.Stats().MaxOpenConnections; n != want[1] {
		t.Errorf("the default pool on %s allows %d connections, want %d", backend, n, want[1])
	}
}

// WithPool never records a pool database/sql would read as unlimited.
func TestWithPoolHoldsItsBounds(t *testing.T) {
	for _, tc := range []struct {
		name             string
		maxOpen, maxIdle int
		lifetime         time.Duration
		want             poolConfig
	}{
		{"as given", 8, 3, time.Hour, poolConfig{8, 3, time.Hour}},
		{"zero max open", 0, 2, time.Hour, poolConfig{DefaultMaxOpen, 2, time.Hour}},
		{"negative max open", -4, 2, time.Hour, poolConfig{DefaultMaxOpen, 2, time.Hour}},
		{"idle above max open", 3, 9, time.Hour, poolConfig{3, 3, time.Hour}},
		{"idle above the fallback max open", 0, 99, time.Hour, poolConfig{DefaultMaxOpen, DefaultMaxOpen, time.Hour}},
		{"negative idle", 3, -1, time.Hour, poolConfig{3, 0, time.Hour}},
		{"no idle", 3, 0, time.Hour, poolConfig{3, 0, time.Hour}},
		{"unlimited lifetime", 3, 1, 0, poolConfig{3, 1, 0}},
		{"negative lifetime", 3, 1, -time.Second, poolConfig{3, 1, DefaultConnLifetime}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s SQL
			WithPool(tc.maxOpen, tc.maxIdle, tc.lifetime)(&s)
			if s.pool != tc.want {
				t.Fatalf("pool = %+v, want %+v", s.pool, tc.want)
			}
		})
	}
}
