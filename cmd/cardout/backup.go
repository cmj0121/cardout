// The backup, restore and snapshot commands: whole-database copies of a SQLite board.

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// BackupCmd copies the whole SQLite database, safe while serve runs.
type BackupCmd struct {
	File string `required:"" help:"Path to write, or - for stdout. The path must not exist yet; it is created mode 0600. With -, the copy is staged next to the database first."`
}

func (c *BackupCmd) Run(logger zerolog.Logger) (err error) {
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	ctx := context.Background()
	// A PostgreSQL DSN is a URL holding the password, never a path to stage beside: sqlstore.Backup
	// refuses it before it touches dst.
	if c.File != "-" || cfg.Driver != "sqlite" {
		if err := sqlstore.Backup(ctx, cfg, c.File); err != nil {
			return err
		}
		logger.Info().Str("file", c.File).Msg("database backed up")
		return nil
	}
	dir, err := os.MkdirTemp(filepath.Dir(cfg.DSN), ".cardout-backup-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	staged := filepath.Join(dir, "cardout.db")
	if err := sqlstore.Backup(ctx, cfg, staged); err != nil {
		return err
	}
	f, err := os.Open(staged)
	if err != nil {
		return err
	}
	defer closeInto(&err, f)
	_, err = io.Copy(os.Stdout, f)
	return err
}

// RestoreCmd replaces the SQLite database with a backup; serve must be stopped.
type RestoreCmd struct {
	File string `required:"" help:"Backup to restore, or - for stdin. It must pass PRAGMA integrity_check and hold a CardOut schema no newer than this binary; an older one is migrated when serve starts."`

	ReplaceDamaged bool `help:"Only for a SQLite database that restore cannot back up because it is damaged: move its files unread to <db>.pre-restore-<time>.damaged, with any -wal, -shm and -journal beside it, and restore. If the command is killed midway, the database may be missing, or in place without its -wal: run the same command again before serve, which would create an empty one or run on an incomplete one."`
}

func (c *RestoreCmd) Run(logger zerolog.Logger) (err error) {
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	if cfg.Driver != "sqlite" {
		return errors.New("restore works on SQLite only; restore PostgreSQL with pg_restore")
	}
	ctx := context.Background()
	release, err := sqlstore.TryLeader(ctx, cfg)
	if err != nil {
		if core.CodeOf(err) == core.Busy {
			return errors.New("the server holds the database lock; stop it before restore")
		}
		return err
	}
	defer release()
	src := c.File
	if src == "-" {
		var dir string
		if dir, err = os.MkdirTemp(filepath.Dir(cfg.DSN), ".cardout-restore-"); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
		src = filepath.Join(dir, "cardout.db")
		if err := writeFile(src, os.Stdin); err != nil {
			return err
		}
	}
	if c.ReplaceDamaged {
		moved, err := sqlstore.RestoreUnread(ctx, cfg, src, time.Now())
		if err != nil {
			return err
		}
		logger.Warn().Str("file", c.File).Strs("moved", moved).Msg("database restored; the files it replaced, if any, were not read or checked, only moved to the paths in moved")
		return nil
	}
	previous, err := sqlstore.Restore(ctx, cfg, src, time.Now())
	if err != nil {
		return err
	}
	logger.Info().Str("file", c.File).Str("previous", previous).Msg("database restored; the replaced one is kept at previous")
	return nil
}

func writeFile(path string, r io.Reader) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer closeInto(&err, f)
	_, err = io.Copy(f, r)
	return err
}

// SnapshotCmd keeps a timestamped copy of the SQLite database, as make up does before it
// starts a new version.
type SnapshotCmd struct {
	Dir  string `default:"snapshots" help:"Directory for the snapshots (created 0700); a relative path is beside the database."`
	Keep int    `default:"5" help:"How many snapshots to keep; older ones in the directory are removed."`
}

func (c *SnapshotCmd) Run(logger zerolog.Logger) error {
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	dir := c.Dir
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(filepath.Dir(cfg.DSN), dir)
	}
	path, err := sqlstore.Snapshot(context.Background(), cfg, dir, c.Keep, time.Now())
	if err != nil {
		return err
	}
	if path == "" {
		logger.Info().Msg("no database yet; no snapshot taken")
		return nil
	}
	logger.Info().Str("file", path).Int("keep", c.Keep).Msg("database snapshot taken")
	return nil
}
