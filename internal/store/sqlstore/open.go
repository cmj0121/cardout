// Opening a store: connecting to SQLite or PostgreSQL and bringing the schema up.

package sqlstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/rs/zerolog"
	_ "modernc.org/sqlite"

	"github.com/cmj0121/cardout/internal/core"
)

// pragmas is what every SQLite connection is opened with.
const pragmas = "_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"

// Open connects to the database cfg names and migrates it.
func Open(ctx context.Context, cfg Config, opts ...Option) (*SQL, error) {
	s := &SQL{now: time.Now, rand: rand.Reader, grace: core.DefaultGraceDays * 24 * time.Hour, logger: zerolog.Nop(),
		pool: poolConfig{maxOpen: DefaultMaxOpen, maxIdle: DefaultMaxIdle, lifetime: DefaultConnLifetime}}
	for _, opt := range opts {
		opt(s)
	}
	if s.noMigrate && cfg.Driver == "sqlite" {
		if _, err := os.Stat(cfg.DSN); errors.Is(err, fs.ErrNotExist) {
			return nil, core.Errorf(core.Invalid, "no database at %s, so no CardOut schema; start the server on it once to create one", cfg.DSN)
		}
	}
	db, d, err := connect(cfg)
	if err != nil {
		return nil, err
	}
	p, err := migrator(db, d)
	if err != nil {
		closeQuietly(db)
		return nil, err
	}
	s.db, s.d, s.migrations, s.single = db, d, p, d.name() == "sqlite"
	if s.noMigrate {
		err = checkSchema(ctx, db, d, p)
	} else if _, err = p.Up(ctx); err != nil {
		err = fmt.Errorf("migrate %s database: %w", d.name(), err) // the DSN may hold a password
	}
	if err == nil && s.fence && !s.single {
		err = db.QueryRowContext(ctx, "UPDATE leader_fence SET epoch = epoch + 1 WHERE id = 1 RETURNING epoch").Scan(&s.epoch)
		if err != nil {
			err = fmt.Errorf("take the leader epoch: %w", err)
		}
	}
	if err != nil {
		closeQuietly(db)
		return nil, err
	}
	// The pool is set after migrating: goose holds a connection for the whole run, and a
	// SQLite Go migration takes a second one.
	d.pool(db, s.pool)
	return s, nil
}

func connect(cfg Config) (*sql.DB, dialect, error) {
	switch cfg.Driver {
	case "sqlite":
		db, err := openSQLiteDB(cfg.DSN)
		return db, sqliteDialect{}, err
	case "postgres":
		pc, err := pgConfig(cfg.DSN)
		if err != nil {
			return nil, nil, fmt.Errorf("open postgres: %w", err)
		}
		return stdlib.OpenDB(*pc), postgresDialect{}, nil
	}
	return nil, nil, fmt.Errorf("unknown database driver %q", cfg.Driver)
}

// defaultConnectTimeout bounds each postgres connection attempt when the DSN sets
// no connect_timeout, so an unreachable host fails startup instead of hanging.
const defaultConnectTimeout = 10 * time.Second

// pgConfig parses dsn, applying defaultConnectTimeout unless it sets connect_timeout.
func pgConfig(dsn string) (*pgx.ConnConfig, error) {
	pc, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	if pc.ConnectTimeout == 0 {
		pc.ConnectTimeout = defaultConnectTimeout
	}
	return pc, nil
}

// OpenSQLite opens the SQLite database at path, applies the pragmas and migrates it.
func OpenSQLite(ctx context.Context, path string, opts ...Option) (*SQL, error) {
	return Open(ctx, Config{Driver: "sqlite", DSN: path}, opts...)
}

// openSQLiteDB opens the file at path with the pragmas. A missing file is created
// 0600; SQLite gives its -wal and -shm files the same mode.
func openSQLiteDB(path string) (*sql.DB, error) {
	if err := createPrivate(path); err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: pragmas}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return db, nil
}

// createPrivate creates path with mode 0600 unless it already exists.
func createPrivate(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	return f.Close()
}
