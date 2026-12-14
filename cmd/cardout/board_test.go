package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

func TestExportImportCommands(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "src.db")
	src, err := sqlstore.OpenSQLite(ctx, srcPath)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := src.CreateRepo(ctx, core.NewRepo{URL: "https://example.invalid/cli/export", Name: "cli"})
	if err != nil {
		t.Fatal(err)
	}
	card, err := src.CreateCard(ctx, core.NewCard{
		Repo: repo.Hash, Type: "task", Subject: "keep", AC: []string{"round trip"},
	}, core.Actor{Kind: "human", Name: "ada"})
	if err != nil {
		t.Fatal(err)
	}
	src.Close()

	out := filepath.Join(dir, "board.json")
	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, srcPath)
	if err := (&ExportCmd{File: out}).Run(zerolog.Nop()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("export mode = %o, want 600", info.Mode().Perm())
	}
	text, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(text), "token_cipher") || strings.Contains(string(text), "ghp_") {
		t.Fatal("export contains a secret field")
	}

	dstPath := filepath.Join(dir, "dst.db")
	t.Setenv(dbDSNEnv, dstPath)
	if err := (&ImportCmd{File: out, OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop()); err != nil {
		t.Fatal(err)
	}
	dst, err := sqlstore.OpenSQLite(ctx, dstPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := dst.GetCard(ctx, card.Key)
	dst.Close()
	if err != nil || got.Subject != "keep" || len(got.AC) != 1 || got.AC[0] != "round trip" {
		t.Fatalf("imported card = %+v, %v", got, err)
	}

	t.Setenv(dbDSNEnv, dstPath)
	err = (&ImportCmd{File: out, OnConflict: "refuse"}).Run(zerolog.Nop())
	if core.CodeOf(err) != core.Conflict || !strings.Contains(err.Error(), "replace") {
		t.Fatalf("second import = %v", err)
	}
}

func TestBoardCommandsRejectUnknownDriver(t *testing.T) {
	cmds := map[string]interface{ Run(zerolog.Logger) error }{
		"export":  &ExportCmd{File: "-"},
		"import":  &ImportCmd{File: "-", OnConflict: core.OnConflictRefuse},
		"down-to": &MigrateDownToCmd{Version: 1},
		"version": &MigrateVersionCmd{},
	}
	for name, cmd := range cmds {
		t.Setenv(dbDriverEnv, "mysql")
		t.Setenv(dbDSNEnv, "x")
		if err := cmd.Run(zerolog.Nop()); err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Errorf("%s with driver mysql: err = %v", name, err)
		}
	}
}

func TestExportToStdout(t *testing.T) {
	st, err := sqlstore.OpenSQLite(context.Background(), useSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	out := swapFile(t, &os.Stdout, "")
	if err := (&ExportCmd{File: "-"}).Run(zerolog.Nop()); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	board, err := core.ReadBoard(out)
	if err != nil {
		t.Fatalf("stdout is not a board file: %v", err)
	}
	if len(board.Repositories) != 0 {
		t.Fatalf("empty database exported %d repositories", len(board.Repositories))
	}
}

func TestExportErrors(t *testing.T) {
	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, filepath.Join(t.TempDir(), "missing", "cardout.db"))
	if err := (&ExportCmd{File: "-"}).Run(zerolog.Nop()); err == nil || !strings.Contains(err.Error(), "open sqlite database") {
		t.Fatalf("export from an unopenable database: err = %v", err)
	}

	st, err := sqlstore.OpenSQLite(context.Background(), useSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	path := filepath.Join(t.TempDir(), "missing", "board.json")
	if err := (&ExportCmd{File: path}).Run(zerolog.Nop()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("export into a missing directory: err = %v", err)
	}
}

// TestExportDoesNotMigrate: export refuses a database whose schema is not this binary's,
// or that has none, and leaves its schema as it found it.
func TestExportDoesNotMigrate(t *testing.T) {
	ctx := context.Background()
	dsn := useSQLite(t)
	if err := (&ExportCmd{File: "-"}).Run(zerolog.Nop()); err == nil || !strings.Contains(err.Error(), "no CardOut schema") {
		t.Fatalf("export from a fresh database: err = %v", err)
	}
	if _, err := os.Stat(dsn); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused export left a file at %s: %v", dsn, err)
	}

	cfg := sqlstore.Config{Driver: "sqlite", DSN: dsn}
	st, err := sqlstore.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := st.SchemaVersion(ctx)
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	older, err := sqlstore.MigrateDownTo(ctx, cfg, 5)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(dbDSNEnv, dsn)
	err = (&ExportCmd{File: "-"}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("schema is at version %d and this binary expects %d", older, latest)) {
		t.Fatalf("export from an older schema: err = %v", err)
	}
	st, err = sqlstore.Open(ctx, cfg, sqlstore.WithoutMigrate())
	if err == nil {
		st.Close()
		t.Fatal("the refused export migrated the schema")
	}
}

func TestImportFromStdin(t *testing.T) {
	st, err := sqlstore.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/cli/stdin", Name: "stdin"}); err != nil {
		t.Fatal(err)
	}
	board, err := st.ExportBoard(context.Background())
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	if err := core.WriteBoard(&text, board); err != nil {
		t.Fatal(err)
	}

	dst := useSQLite(t)
	swapFile(t, &os.Stdin, text.String())
	if err := (&ImportCmd{File: "-", OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop()); err != nil {
		t.Fatal(err)
	}
	st, err = sqlstore.OpenSQLite(context.Background(), dst)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.ExportBoard(context.Background())
	if err != nil || len(got.Repositories) != 1 || got.Repositories[0].Name != "stdin" {
		t.Fatalf("imported board = %+v, %v", got.Repositories, err)
	}
}

func TestImportRefusesUnknownWorkspace(t *testing.T) {
	useSQLite(t)
	swapFile(t, &os.Stdin, `{"format":"cardout-board","version":3,"exportedAt":"2026-06-01T00:00:00.000Z","repositories":[
		{"hash":"00ABCDEF","workspace":"acme","name":"x","nextId":1,"url":null,"defaultBranch":null,"readStatus":"unknown",
		"lastReadError":null,"lastReadAt":null,"rulesHash":null,"cursorAt":null,"lastCheckAt":null,"rules":null,"cards":[]}]}`)
	err := (&ImportCmd{File: "-", OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop())
	if core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "unknown workspace acme; create it first") {
		t.Fatalf("import into a missing workspace: err = %v", err)
	}
}

func TestImportErrors(t *testing.T) {
	useSQLite(t)
	swapFile(t, &os.Stdin, "{not json")
	err := (&ImportCmd{File: "-", OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop())
	if err == nil || !strings.HasPrefix(err.Error(), "import: ") || core.CodeOf(err) != core.Invalid {
		t.Fatalf("import of bad JSON from stdin: err = %v", err)
	}

	missing := filepath.Join(t.TempDir(), "none.json")
	if err := (&ImportCmd{File: missing, OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("import of a missing file: err = %v", err)
	}

	t.Setenv(dbDSNEnv, filepath.Join(t.TempDir(), "missing", "cardout.db"))
	if err := (&ImportCmd{File: missing, OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop()); err == nil || strings.Contains(err.Error(), "server holds") {
		t.Fatalf("import with an unlockable database: err = %v", err)
	}
}

func TestImportRefusedWhileServerHoldsLock(t *testing.T) {
	holdLeader(t, useSQLite(t))
	err := (&ImportCmd{File: "-", OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "stop it before import") {
		t.Fatalf("import under a held lock: err = %v", err)
	}
}
