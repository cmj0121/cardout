package sqlstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
)

// counted is what COUNT(*) says table holds.
func counted(t *testing.T, s *SQL, table string) int64 {
	t.Helper()
	var n int64
	if err := s.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestTableRows: the two tables' sizes are the rows they hold. PostgreSQL answers its estimate,
// nothing for a table never analysed and the count once it is; SQLite answers the rows ever
// inserted, so a deleted row is still counted.
func TestTableRows(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	for range 3 {
		if err := s.RecordAudit(ctx, "test.rows", nil); err != nil {
			t.Fatal(err)
		}
	}
	audit, activity := counted(t, s, "audit_log"), counted(t, s, "activity")
	if audit < 3 || activity == 0 {
		t.Fatalf("the fixture holds %d audit and %d activity rows", audit, activity)
	}
	got, err := s.TableRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if backend == "postgres" {
		if len(got) != 0 {
			t.Fatalf("TableRows before ANALYZE = %v, want neither table", got)
		}
		if _, err := s.db.Exec("ANALYZE audit_log"); err != nil {
			t.Fatal(err)
		}
		if got, err = s.TableRows(ctx); err != nil || len(got) != 1 || got["audit_log"] != audit {
			t.Fatalf("TableRows with audit_log alone analysed = %v, %v", got, err)
		}
		if _, err := s.db.Exec("ANALYZE audit_log; ANALYZE activity"); err != nil {
			t.Fatal(err)
		}
		if got, err = s.TableRows(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 2 || got["audit_log"] != audit || got["activity"] != activity {
		t.Fatalf("TableRows = %v, want audit_log %d and activity %d", got, audit, activity)
	}
	if backend != "sqlite" {
		return
	}
	if _, err := s.db.Exec("DELETE FROM activity WHERE seq = (SELECT MIN(seq) FROM activity)"); err != nil {
		t.Fatal(err)
	}
	if got, err = s.TableRows(ctx); err != nil || got["activity"] != activity || counted(t, s, "activity") != activity-1 {
		t.Fatalf("TableRows after a delete = %v, %v, want activity still %d", got, err, activity)
	}
	empty, err := open(t).TableRows(ctx)
	if err != nil || len(empty) != 2 || empty["activity"] != 0 {
		t.Fatalf("TableRows of a store without cards = %v, %v, want activity 0", empty, err)
	}
}

// TestTableRowsErrors: a database that does not answer is an error, not a size.
func TestTableRowsErrors(t *testing.T) {
	s := open(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := s.TableRows(ctx); err == nil {
		t.Fatalf("TableRows on a cancelled context = %v, want an error", got)
	}
}

// TestStats: the pool the metrics read is the one WithPool sized.
func TestStats(t *testing.T) {
	s := openStore(t, WithPool(7, 2, 0))
	want := 7
	if backend == "sqlite" {
		want = s.db.Stats().MaxOpenConnections
	}
	if got := s.Stats(); got.MaxOpenConnections != want || got.MaxOpenConnections == 0 {
		t.Fatalf("Stats().MaxOpenConnections = %d, want %d", got.MaxOpenConnections, want)
	}
}

// TestTableRowsPlainRole: a role that is no superuser, owns nothing and may not read either
// table still learns their sizes, and only those of the store's schema: a larger audit_log in
// another schema is not the one read.
func TestTableRowsPlainRole(t *testing.T) {
	if backend != "postgres" {
		t.Skip("reads PostgreSQL's catalogue")
	}
	s := fixture(t)
	ctx := context.Background()
	if err := s.RecordAudit(ctx, "test.rows", nil); err != nil {
		t.Fatal(err)
	}
	audit, activity := counted(t, s, "audit_log"), counted(t, s, "activity")
	b := make([]byte, 4)
	rand.Read(b)
	id := hex.EncodeToString(b)
	role, password, decoy := "cardout_rows_"+id, id+"pw", "decoy_"+id
	var schema string
	if err := s.db.QueryRow("SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db, err := sql.Open("pgx", os.Getenv(pgDSNEnv))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, q := range []string{"DROP SCHEMA IF EXISTS " + decoy + " CASCADE", "DROP OWNED BY " + role, "DROP ROLE " + role} {
			if _, err := db.Exec(q); err != nil {
				t.Errorf("%s: %v", q, err)
			}
		}
	})
	for _, q := range []string{
		"CREATE ROLE " + role + " LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '" + password + "'",
		"GRANT USAGE ON SCHEMA " + schema + " TO " + role,
		"CREATE SCHEMA " + decoy,
		"CREATE TABLE " + decoy + ".audit_log AS SELECT g FROM generate_series(1, 500) g",
		"ANALYZE " + decoy + ".audit_log",
		"ANALYZE audit_log",
		"ANALYZE activity",
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	u, err := url.Parse(testDSN(t, s))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, password)
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("SELECT 1 FROM audit_log LIMIT 1"); err == nil {
		t.Fatal("the plain role may read audit_log, so the test proves nothing")
	}
	plain := &SQL{db: db, d: postgresDialect{}}
	got, err := plain.TableRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["audit_log"] != audit || got["activity"] != activity {
		t.Fatalf("TableRows as a plain role = %v, want audit_log %d and activity %d", got, audit, activity)
	}
}

// testDSN is the PostgreSQL URL whose search_path is the schema s runs in.
func testDSN(t *testing.T, s *SQL) string {
	t.Helper()
	var schema string
	if err := s.db.QueryRow("SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(os.Getenv(pgDSNEnv))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}
