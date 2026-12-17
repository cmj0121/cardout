// Backing up, checking, restoring and snapshotting a SQLite database file.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/cmj0121/cardout/internal/core"
)

// snapshotLayout names a snapshot by its UTC time, so names sort oldest first.
const snapshotLayout = "20060102T150405.000Z"

// requireSQLite refuses a PostgreSQL database: pg_dump and pg_restore back it up.
func requireSQLite(cfg Config) error {
	if cfg.Driver != "sqlite" && cfg.Driver != "" {
		return core.Errorf(core.Invalid, "backup, restore and snapshot work on SQLite only; back up PostgreSQL with pg_dump and pg_restore")
	}
	if _, err := os.Stat(cfg.DSN); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return core.Errorf(core.NotFound, "no database at %s", cfg.DSN)
		}
		return err
	}
	return nil
}

// Backup copies the SQLite database cfg names to dst with VACUUM INTO, one read transaction,
// so it is safe while the server writes. dst is created 0600, holds every table (tokens,
// sessions and keys included), passes PRAGMA integrity_check, and must not exist yet.
func Backup(ctx context.Context, cfg Config, dst string) (err error) {
	if err := requireSQLite(cfg); err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return core.Errorf(core.Invalid, "%s already exists", dst)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		if rmErr := os.Remove(tmpPath); err == nil && rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			err = rmErr
		}
	}()
	if err := tmp.Close(); err != nil {
		return err
	}
	db, err := openSQLiteDB(cfg.DSN)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", tmpPath)
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("backup %s: %w", cfg.DSN, err)
	}
	if _, err := CheckBackup(ctx, tmpPath); err != nil {
		return err
	}
	// A link fails when dst appeared meanwhile, where a rename would replace it.
	return os.Link(tmpPath, dst)
}

// CheckBackup opens the SQLite file at path read only, checks it passes PRAGMA integrity_check
// and holds a CardOut schema, and returns its schema version.
func CheckBackup(ctx context.Context, path string) (_ int64, err error) {
	if _, err := os.Stat(path); err != nil {
		return 0, err
	}
	dsn := (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return 0, fmt.Errorf("open %s: %w", path, err)
	}
	defer closeInto(&err, db)
	rows, err := db.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return 0, fmt.Errorf("check %s: %w", path, err)
	}
	var problems []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			closeQuietly(rows)
			return 0, err
		}
		if line != "ok" {
			problems = append(problems, line)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, fmt.Errorf("check %s: %w", path, err)
	}
	if len(problems) > 0 {
		return 0, core.Errorf(core.Invalid, "%s fails PRAGMA integrity_check: %s", path, strings.Join(problems, "; "))
	}
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)", goose.DefaultTablename).Scan(&exists); err != nil {
		return 0, fmt.Errorf("check %s: %w", path, err)
	}
	if !exists {
		return 0, core.Errorf(core.Invalid, "%s has no CardOut schema", path)
	}
	var version int64
	if err := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version_id), 0) FROM "+goose.DefaultTablename+" WHERE is_applied").Scan(&version); err != nil {
		return 0, fmt.Errorf("check %s: %w", path, err)
	}
	return version, nil
}

// latestSQLiteSchema is the newest schema version this binary migrates a SQLite database to.
func latestSQLiteSchema() (int64, error) {
	// The provider needs a handle but does not connect to list its sources.
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return 0, err
	}
	defer closeQuietly(db)
	p, err := migrator(db, sqliteDialect{})
	if err != nil {
		return 0, err
	}
	src := p.ListSources()
	return src[len(src)-1].Version, nil
}

// stageRestore copies the backup at src beside the database cfg names and checks the copy.
func stageRestore(ctx context.Context, cfg Config, src string) (tmpPath string, err error) {
	if cfg.Driver != "sqlite" && cfg.Driver != "" {
		return "", requireSQLite(cfg)
	}
	tmp, err := os.CreateTemp(filepath.Dir(cfg.DSN), "."+filepath.Base(cfg.DSN)+".*.restore")
	if err != nil {
		return "", err
	}
	tmpPath = tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name()) // a failed return clears tmpPath
		}
	}()
	if err := copyFrom(tmp, src); err != nil {
		closeQuietly(tmp)
		return "", err
	}
	if err := errors.Join(tmp.Sync(), tmp.Close()); err != nil {
		return "", err
	}
	// src is read once: the copy is what is checked and put in place, so a file swapped at src
	// after a check is never restored unchecked
	have, err := CheckBackup(ctx, tmpPath)
	if e, ok := errors.AsType[*core.Error](err); ok {
		return "", core.Errorf(e.Code, "%s", strings.ReplaceAll(e.Message, tmpPath, src))
	} else if err != nil {
		return "", fmt.Errorf("restore %s: %w", src, err)
	}
	want, err := latestSQLiteSchema()
	if err != nil {
		return "", err
	}
	if have > want {
		return "", core.Errorf(core.Invalid, "the backup's schema is at version %d, newer than this binary knows (%d); restore it with a binary that matches", have, want)
	}
	return tmpPath, nil
}

// Restore replaces the SQLite database cfg names with the backup at src; the caller holds the
// leader lock, so no server writes it meanwhile. src is read once, into a copy beside the
// database: that copy, the one put in place, must pass CheckBackup and not be newer than this
// binary; an older one is migrated by the next serve. The database it replaces
// is first backed up to <db>.pre-restore-<time>, whose path Restore returns ("" when there was
// no database).
func Restore(ctx context.Context, cfg Config, src string, now time.Time) (previous string, err error) {
	tmpPath, err := stageRestore(ctx, cfg, src)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := os.Stat(cfg.DSN); err == nil {
		previous = cfg.DSN + ".pre-restore-" + now.UTC().Format(snapshotLayout)
		if err := Backup(ctx, cfg, previous); err != nil {
			return "", fmt.Errorf("keep the current database: %w; nothing was replaced. Only if that database is damaged, --replace-damaged moves its files aside unread and restores over it", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	// A -wal left beside the restored file would be replayed into it.
	for _, side := range []string{cfg.DSN + "-wal", cfg.DSN + "-shm"} {
		if err := os.Remove(side); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return previous, err
		}
	}
	if err := os.Rename(tmpPath, cfg.DSN); err != nil {
		return previous, err
	}
	return previous, nil
}

// RestoreUnread is Restore for a database that cannot be read: it never opens the one it replaces,
// but moves its files as they are to <db>.pre-restore-<time>.damaged, and their -wal, -shm and
// -journal under the same name. It returns the paths they are at now.
func RestoreUnread(ctx context.Context, cfg Config, src string, now time.Time) (moved []string, err error) {
	tmpPath, err := stageRestore(ctx, cfg, src)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmpPath)
		}
	}()
	aside := cfg.DSN + ".pre-restore-" + now.UTC().Format(snapshotLayout) + ".damaged"
	var moves []move
	// The database goes last, and a stale -wal at a new name would be replayed into it.
	for _, suffix := range []string{"-wal", "-shm", "-journal", ""} {
		if _, err := os.Lstat(aside + suffix); err == nil {
			return nil, core.Errorf(core.Invalid, "%s already exists", aside+suffix)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if _, err := os.Lstat(cfg.DSN + suffix); err == nil {
			moves = append(moves, move{cfg.DSN + suffix, aside + suffix})
			moved = append(moved, aside+suffix)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	if err := swap(append(moves, move{tmpPath, cfg.DSN})); err != nil {
		return nil, err
	}
	return moved, nil
}

type move struct{ from, to string }

// swap makes the moves in order, within one directory: the old files aside, then the restored one
// into place. When a step fails it undoes the steps before it, last first, and stops at one it
// cannot undo: a -wal put back beside another database would be replayed into it.
func swap(moves []move) (err error) {
	dir := filepath.Dir(moves[0].from)
	done := 0
	for _, m := range moves {
		if done == len(moves)-1 {
			// The old -wal must be gone from the disk before the restored file can be there.
			if err = syncDir(dir); err != nil {
				break
			}
		}
		if err = os.Rename(m.from, m.to); err != nil {
			break
		}
		done++
	}
	if err == nil {
		err = syncDir(dir)
	}
	if err == nil {
		return nil
	}
	for i, m := range slices.Backward(moves[:done]) {
		if undoErr := os.Rename(m.to, m.from); undoErr != nil {
			var where []string
			for _, left := range moves[:i+1] {
				where = append(where, fmt.Sprintf("%s is now at %s", left.from, left.to))
			}
			return fmt.Errorf("%w; putting the files back failed too: %w; %s", err, undoErr, strings.Join(where, ", "))
		}
	}
	return errors.Join(fmt.Errorf("%w; the old files are back in place", err), syncDir(dir))
}

// syncDir makes the names in dir durable, where the platform can sync a directory.
func syncDir(dir string) (err error) {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer closeInto(&err, f)
	if err := f.Sync(); err != nil && !errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, syscall.EINVAL) {
		return err
	}
	return nil
}

func copyFrom(dst *os.File, src string) (err error) {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer closeInto(&err, f)
	_, err = io.Copy(dst, f)
	return err
}

// Snapshot backs the SQLite database cfg names up to dir/cardout-<UTC time>.db and removes all
// but the newest keep snapshots there. With no database yet it writes nothing and returns "".
func Snapshot(ctx context.Context, cfg Config, dir string, keep int, now time.Time) (string, error) {
	if keep < 1 {
		return "", core.Errorf(core.Invalid, "keep must be at least 1, got %d", keep)
	}
	if err := requireSQLite(cfg); err != nil {
		if core.CodeOf(err) == core.NotFound {
			return "", nil
		}
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "cardout-"+now.UTC().Format(snapshotLayout)+".db")
	if err := Backup(ctx, cfg, path); err != nil {
		return "", err
	}
	return path, pruneSnapshots(dir, keep)
}

func pruneSnapshots(dir string, keep int) error {
	all, err := filepath.Glob(filepath.Join(dir, "cardout-*.db"))
	if err != nil {
		return err
	}
	slices.Sort(all)
	for _, old := range all[:max(len(all)-keep, 0)] {
		if err := os.Remove(old); err != nil {
			return err
		}
	}
	return nil
}

// closeInto closes c and keeps its error in *err unless an earlier error is already there.
func closeInto(err *error, c io.Closer) {
	if cerr := c.Close(); *err == nil {
		*err = cerr
	}
}
