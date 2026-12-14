// The goose migrations: checking, reading and rolling back the schema version.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/migrations"
)

// checkSchema refuses a database whose schema is not the latest p embeds, without writing:
// goose would create its version table on a fresh database, so whether it exists is checked first.
func checkSchema(ctx context.Context, db *sql.DB, d dialect, p *goose.Provider) error {
	exists, err := hasSchema(ctx, db, d)
	if err != nil {
		return err
	}
	if !exists {
		return core.Errorf(core.Invalid, "the database has no CardOut schema; start the server on it once to create one")
	}
	have, want, err := p.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("check %s schema: %w", d.name(), err)
	}
	switch {
	case have < want:
		return core.Errorf(core.Invalid, "the schema is at version %d and this binary expects %d; use the binary that matches it, or start this one's server to migrate first", have, want)
	case have > want:
		return core.Errorf(core.Invalid, "the schema is at version %d, newer than this binary knows (%d); use a binary that matches it", have, want)
	}
	return nil
}

// hasSchema reports whether db holds goose's version table, without creating it.
func hasSchema(ctx context.Context, db *sql.DB, d dialect) (bool, error) {
	vs, err := database.NewStore(d.goose(), goose.DefaultTablename)
	if err != nil {
		return false, err
	}
	exists, err := vs.(database.StoreExtender).TableExists(ctx, db)
	if errors.Is(err, errors.ErrUnsupported) { // goose has no such query for SQLite
		err = db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)", goose.DefaultTablename).Scan(&exists)
	}
	if err != nil {
		return false, fmt.Errorf("check %s schema: %w", d.name(), err)
	}
	return exists, nil
}

// SchemaVersionOf returns the schema version the database cfg names is at, without migrating
// or writing it: 0 when there is no database or no CardOut schema yet.
func SchemaVersionOf(ctx context.Context, cfg Config) (int64, error) {
	if cfg.Driver == "sqlite" {
		if _, err := os.Stat(cfg.DSN); errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
	}
	db, d, err := connect(cfg)
	if err != nil {
		return 0, err
	}
	defer closeQuietly(db)
	exists, err := hasSchema(ctx, db, d)
	if err != nil || !exists {
		return 0, err
	}
	p, err := migrator(db, d)
	if err != nil {
		return 0, err
	}
	return p.GetDBVersion(ctx)
}

// MigrateDownTo rolls the database cfg names back to version with the migrations Open
// applies, and returns the version it is at afterwards.
func MigrateDownTo(ctx context.Context, cfg Config, version int64) (int64, error) {
	db, d, err := connect(cfg)
	if err != nil {
		return 0, err
	}
	defer closeQuietly(db)
	p, err := migrator(db, d)
	if err != nil {
		return 0, err
	}
	have, err := p.GetDBVersion(ctx)
	if err != nil {
		return 0, err
	}
	known := slices.ContainsFunc(p.ListSources(), func(s *goose.Source) bool { return s.Version == version })
	if version < 1 || !known {
		return 0, core.Errorf(core.Invalid, "no schema version %d to roll back to", version)
	}
	if version >= have {
		return 0, core.Errorf(core.Invalid, "the schema is at version %d; roll back only to an earlier one", have)
	}
	if _, err := p.DownTo(ctx, version); err != nil {
		return 0, fmt.Errorf("migrate %s database down to %d: %w", d.name(), version, err)
	}
	return p.GetDBVersion(ctx)
}

// migrator is the goose Provider over d's embedded migrations.
func migrator(db *sql.DB, d dialect) (*goose.Provider, error) {
	fsys, err := fs.Sub(migrations.FS, d.name())
	if err != nil {
		return nil, err
	}
	gopts, err := d.gooseOptions()
	if err != nil {
		return nil, fmt.Errorf("migrations: %w", err)
	}
	p, err := goose.NewProvider(d.goose(), db, fsys, gopts...)
	if err != nil {
		return nil, fmt.Errorf("migrations: %w", err)
	}
	return p, nil
}
