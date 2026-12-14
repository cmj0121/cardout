// The migrations SQLite needs in Go, as it cannot alter a table's constraints in place.

package sqlstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"

	"github.com/pressly/goose/v3"
)

// sqliteMigrations are the SQLite migrations written in Go: a CHECK change needs
// the table rebuild, which must run with foreign keys off, outside a transaction.
func sqliteMigrations() []*goose.Migration {
	return []*goose.Migration{
		goose.NewGoMigration(6,
			&goose.GoFunc{RunDB: func(ctx context.Context, db *sql.DB) error {
				return rebuildCards(ctx, db, statusesQueued, "", "UPDATE cards SET status = 'queued' WHERE status = 'initial' AND pick_agent IS NOT NULL")
			}},
			&goose.GoFunc{RunDB: func(ctx context.Context, db *sql.DB) error {
				return rebuildCards(ctx, db, statusesNoQueue, "UPDATE cards SET status = 'initial' WHERE status = 'queued'", "")
			}}),
		goose.NewGoMigration(15,
			&goose.GoFunc{RunDB: func(ctx context.Context, db *sql.DB) error {
				return withoutForeignKeys(ctx, db, workspacesUp)
			}},
			&goose.GoFunc{RunDB: func(ctx context.Context, db *sql.DB) error {
				return withoutForeignKeys(ctx, db, workspacesDown)
			}}),
		goalsMigration(sqliteDialect{}),
	}
}

// workspacesUp adds the workspaces, with the default one at id 1 owning every repo. A
// REFERENCES column with a non-NULL default is only added with foreign keys off.
var workspacesUp = []string{
	`CREATE TABLE workspaces (
    id          INTEGER PRIMARY KEY,
    slug        TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    plan        TEXT NOT NULL DEFAULT 'free',
    state       TEXT NOT NULL DEFAULT 'ok' CHECK (state IN ('ok','grace','read_only')),
    grace_until TEXT,
    key_cipher  BLOB,
    created_at  TEXT NOT NULL
)`,
	"INSERT INTO workspaces (id, slug, name, plan, created_at) VALUES (1, 'default', 'Default', 'unlimited', strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))",
	"ALTER TABLE repos ADD COLUMN workspace_id INTEGER NOT NULL DEFAULT 1 REFERENCES workspaces(id)",
	"DROP INDEX repos_url",
	"CREATE UNIQUE INDEX repos_url ON repos(workspace_id, url) WHERE url IS NOT NULL",
}

// repoColsV14 are the repos columns at migration 14, which workspacesDown keeps.
const repoColsV14 = "hash, name, next_id, url, token_cipher, token_salt, token_nonce, default_branch, read_status, last_read_error, " +
	"last_read_at, cursor_sha, cursor_at, rules_hash, last_check_at, token_login, rules_file"

// workspacesDown rebuilds repos without workspace_id: SQLite cannot drop a column a foreign
// key or an index uses. It fails on a URL two workspaces share.
var workspacesDown = []string{
	`CREATE TABLE repos_new (
    hash            TEXT PRIMARY KEY CHECK (length(hash) = 8),
    name            TEXT NOT NULL,
    next_id         INTEGER NOT NULL DEFAULT 1,
    url             TEXT,
    token_cipher    BLOB,
    token_salt      BLOB,
    token_nonce     BLOB,
    default_branch  TEXT,
    read_status     TEXT NOT NULL DEFAULT 'unknown' CHECK (read_status IN ('unknown','ok','unreadable')),
    last_read_error TEXT,
    last_read_at    TEXT,
    cursor_sha      TEXT,
    cursor_at       TEXT,
    rules_hash      TEXT,
    last_check_at   TEXT,
    token_login     TEXT REFERENCES github_accounts(login) ON DELETE SET NULL,
    rules_file      TEXT
)`,
	"INSERT INTO repos_new (" + repoColsV14 + ") SELECT " + repoColsV14 + " FROM repos",
	"DROP TABLE repos",
	"ALTER TABLE repos_new RENAME TO repos",
	"CREATE UNIQUE INDEX repos_url ON repos(url) WHERE url IS NOT NULL",
	"DROP TABLE workspaces",
}

// cardColsV6 are the cards columns at migration 6, which rebuildCards keeps.
const cardColsV6 = "key, repo, id, type, status, subject, summary, ac, parent, rank, pick_at, pick_agent, branch, pr, created_at, updated_at, " +
	"lease_at, passed_at, verify_failures, merge_checks, merge_due_at, verify_base"

const (
	statusesQueued  = "'initial','queued','planning','processing','verifying','merged','closed','blocked'"
	statusesNoQueue = "'initial','planning','processing','verifying','merged','closed','blocked'"
)

// rebuildCards recreates the cards table with the status CHECK over statuses, keeping
// every row, running before and after the rebuild (each when set) in its transaction, and
// fails unless foreign_key_check is clean.
func rebuildCards(ctx context.Context, db *sql.DB, statuses, before, after string) error {
	steps := []string{
		`CREATE TABLE cards_new (
    key             TEXT PRIMARY KEY,
    repo            TEXT NOT NULL REFERENCES repos(hash),
    id              INTEGER NOT NULL,
    type            TEXT NOT NULL CHECK (type IN ('epic','story','task','bug')),
    status          TEXT NOT NULL CHECK (status IN (` + statuses + `)),
    subject         TEXT NOT NULL,
    summary         TEXT NOT NULL DEFAULT '',
    ac              TEXT NOT NULL DEFAULT '[]',
    parent          TEXT REFERENCES cards(key),
    rank            INTEGER NOT NULL,
    pick_at         TEXT,
    pick_agent      TEXT,
    branch          TEXT,
    pr              TEXT,
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    lease_at        TEXT,
    passed_at       TEXT,
    verify_failures INTEGER NOT NULL DEFAULT 0,
    merge_checks    INTEGER NOT NULL DEFAULT 0,
    merge_due_at    TEXT,
    verify_base     TEXT,
    UNIQUE (repo, id)
)`,
		"INSERT INTO cards_new (" + cardColsV6 + ") SELECT " + cardColsV6 + " FROM cards",
		"DROP TABLE cards",
		"ALTER TABLE cards_new RENAME TO cards",
		"CREATE INDEX cards_repo_rank ON cards(repo, rank)",
		"CREATE INDEX cards_parent ON cards(parent)",
	}
	if before != "" {
		steps = append([]string{before}, steps...)
	}
	if after != "" {
		steps = append(steps, after)
	}
	return withoutForeignKeys(ctx, db, steps)
}

// withoutForeignKeys runs steps in one transaction on a connection with foreign keys off, as a
// table rebuild or a REFERENCES column with a default needs, and fails unless
// foreign_key_check is clean afterwards.
func withoutForeignKeys(ctx context.Context, db *sql.DB, steps []string) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer closeQuietly(conn)
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return err
	}
	defer func() {
		if _, perr := conn.ExecContext(context.Background(), "PRAGMA foreign_keys=ON"); perr != nil {
			discard(conn)
			if err == nil {
				err = perr
			}
		}
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	for _, q := range steps {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	var table, parent string
	var rowid sql.NullInt64
	var fk int
	err = tx.QueryRowContext(ctx, "PRAGMA foreign_key_check").Scan(&table, &rowid, &parent, &fk)
	if err == nil {
		return fmt.Errorf("foreign key check: %s row %d references a missing %s", table, rowid.Int64, parent)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return tx.Commit()
}

// discard marks conn bad so the pool closes it instead of reusing it with foreign keys off.
// Raw answers the driver.ErrBadConn it is handed, so its error is expected.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}
