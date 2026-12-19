// What the metrics read of the database: the connection pool's state and the size of the tables
// that only grow.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
)

// Stats is the state of the connection pool the store's queries run on, the one WithPool sizes.
func (s *SQL) Stats() sql.DBStats { return s.db.Stats() }

// Neither query scans a table. sqliteTableRows reads the largest seq of each, the end of its
// rowid tree: both are INTEGER PRIMARY KEY AUTOINCREMENT, so it is how many rows were ever
// inserted, and SQLite's one connection is held for a lookup, not a count. pgTableRows reads the
// planner's estimate. to_regclass resolves a name as a query of the store would, through the
// connection's search_path, so another schema's table of the same name is never the one read;
// pg_class needs no privilege on the tables and row-level security does not apply to it.
const (
	sqliteTableRows = `SELECT 'audit_log', COALESCE(MAX(seq), 0) FROM audit_log
		UNION ALL SELECT 'activity', COALESCE(MAX(seq), 0) FROM activity`
	pgTableRows = `SELECT c.relname, c.reltuples FROM pg_class c
		WHERE c.oid IN (to_regclass('audit_log'), to_regclass('activity'))`
)

// TableRows estimates how many rows audit_log and activity hold, by table name. On SQLite it is
// the rows ever inserted, which rows since deleted (a repository's activity, a replaced import)
// leave too high. On PostgreSQL it is the estimate of the last VACUUM or ANALYZE, which lags the
// table; a table never analysed, which PostgreSQL reports as -1, is left out of the answer
// until autovacuum first analyses it.
func (s *SQL) TableRows(ctx context.Context) (map[string]int64, error) {
	query := pgTableRows
	if s.single {
		query = sqliteTableRows
	}
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("table rows: %w", err)
	}
	defer closeQuietly(rows)
	out := map[string]int64{}
	for rows.Next() {
		var table string
		var n float64
		if err := rows.Scan(&table, &n); err != nil {
			return nil, fmt.Errorf("table rows: %w", err)
		}
		if n >= 0 {
			out[table] = int64(n)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("table rows: %w", err)
	}
	return out, nil
}
