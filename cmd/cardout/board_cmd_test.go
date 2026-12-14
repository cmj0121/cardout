package main

import (
	"context"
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
