// The migrate command: prints the schema version, or rolls the schema back.

package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

type MigrateCmd struct {
	DownTo  MigrateDownToCmd  `cmd:"" name:"down-to" help:"Roll the schema back to <version>, to run an older cardout binary (stop the server first)."`
	Version MigrateVersionCmd `cmd:"" help:"Print the schema version the database is at (0 without one), without migrating it; safe while serve runs."`
}

type MigrateVersionCmd struct{}

func (c *MigrateVersionCmd) Run(zerolog.Logger) error {
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	v, err := sqlstore.SchemaVersionOf(context.Background(), cfg)
	if err != nil {
		return err
	}
	_, err = fmt.Println(v)
	return err
}

type MigrateDownToCmd struct {
	Version int64 `arg:"" help:"Schema version to roll back to (e.g. 5)."`
}

func (c *MigrateDownToCmd) Run(logger zerolog.Logger) error {
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	release, err := sqlstore.TryLeader(context.Background(), cfg)
	if err != nil {
		if core.CodeOf(err) == core.Busy {
			return errors.New("the server holds the database lock; stop it before migrate down-to")
		}
		return err
	}
	defer release()
	v, err := sqlstore.MigrateDownTo(context.Background(), cfg, c.Version)
	if err != nil {
		return err
	}
	logger.Info().Str("driver", cfg.Driver).Int64("schema", v).Msg("database migrated down")
	return nil
}
