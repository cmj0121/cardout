// The export and import commands: the board as one JSON file.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// ExportCmd writes the board as JSON. File "-" is stdout.
type ExportCmd struct {
	File string `required:"" help:"Path to write, or - for stdout. A path is created mode 0600. Each repository outside the default workspace carries its workspace slug; members, grants, tokens and installations are not exported."`
}

func (c *ExportCmd) Run(logger zerolog.Logger) (err error) {
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := openDB(ctx, cfg, nil, logger, sqlstore.WithoutMigrate())
	if err != nil {
		return err
	}
	defer closeInto(&err, st)
	board, err := st.ExportBoard(ctx)
	if err != nil {
		return err
	}
	if c.File == "-" {
		return core.WriteBoard(os.Stdout, board)
	}
	f, err := os.OpenFile(c.File, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer closeInto(&err, f)
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	return core.WriteBoard(f, board)
}

// ImportCmd reads a board JSON file. File "-" is stdin.
type ImportCmd struct {
	File       string `required:"" help:"Path to read, or - for stdin. Each repository goes to the workspace the file names (default when none); a workspace the database does not have refuses the file, so create it first."`
	OnConflict string `name:"on-conflict" default:"refuse" enum:"refuse,replace" help:"refuse leaves the database unchanged when a repository already exists. replace deletes each repository whose hash is already present, then imports it. A URL owned by a different hash in the same workspace, or a hash that belongs to a different workspace, is still refused. replace drops stored tokens for those repositories, because the file has none."`
}

func (c *ImportCmd) Run(logger zerolog.Logger) (err error) {
	cfg, err := dbConfig()
	if err != nil {
		return err
	}
	ctx := context.Background()
	release, err := sqlstore.TryLeader(ctx, cfg)
	if err != nil {
		if core.CodeOf(err) == core.Busy {
			return errors.New("the server holds the database lock; stop it before import")
		}
		return err
	}
	defer release()
	board, err := readBoardFile(c.File)
	if err != nil {
		return err
	}
	st, err := openDB(ctx, cfg, nil, logger, sqlstore.WithLeaderFence())
	if err != nil {
		return err
	}
	defer closeInto(&err, st)
	res, err := st.ImportBoard(ctx, board, c.OnConflict)
	if err != nil {
		return err
	}
	logger.Info().Int("repositories", res.Repositories).Int("replaced", res.Replaced).Msg("board imported")
	return nil
}

func readBoardFile(path string) (_ core.BoardFile, err error) {
	if path != "-" {
		f, openErr := os.Open(path)
		if openErr != nil {
			return core.BoardFile{}, openErr
		}
		defer closeInto(&err, f)
		return core.ReadBoard(f)
	}
	board, err := core.ReadBoard(os.Stdin)
	if err != nil {
		return core.BoardFile{}, fmt.Errorf("import: %w", err)
	}
	return board, nil
}

// closeInto closes c and keeps its error in *err unless an earlier error is already there.
func closeInto(err *error, c io.Closer) {
	if cerr := c.Close(); *err == nil {
		*err = cerr
	}
}
