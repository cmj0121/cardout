package main

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// TestMigrateVersion: make up reads the schema version from stdout before a switch, while the
// running server holds the leader lock.
func TestMigrateVersion(t *testing.T) {
	dsn := useSQLite(t)
	read := func() string {
		t.Helper()
		out := swapFile(t, &os.Stdout, "")
		if err := (&MigrateVersionCmd{}).Run(zerolog.Nop()); err != nil {
			t.Fatal(err)
		}
		if _, err := out.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := read(); got != "0\n" {
		t.Fatalf("no database: stdout %q, want 0", got)
	}
	st, err := sqlstore.OpenSQLite(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := st.SchemaVersion(context.Background())
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	holdLeader(t, dsn)
	t.Setenv(dbDSNEnv, dsn)
	if got, want := read(), fmt.Sprintf("%d\n", latest); got != want {
		t.Fatalf("stdout %q, want %q", got, want)
	}
}

func TestMigrateDownTo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cardout.db")
	st, err := sqlstore.OpenSQLite(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := st.SchemaVersion(context.Background()); err != nil || v != 38 {
		t.Fatalf("SchemaVersion = %d, %v", v, err)
	}
	st.Close()
	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, path)

	var cli CLI
	p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := p.Parse([]string{"migrate", "down-to", "5"})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	ctx.Bind(zerolog.New(&logs))
	if err := ctx.Run(); err != nil {
		t.Fatalf("migrate down-to 5: %v", err)
	}
	if !strings.Contains(logs.String(), `"schema":5`) {
		t.Fatalf("log = %s", logs.String())
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int64
	if err := db.QueryRow("SELECT max(version_id) FROM goose_db_version").Scan(&v); err != nil || v != 5 {
		t.Fatalf("schema after down-to = %d, %v", v, err)
	}
	if _, err := p.Parse([]string{"migrate", "down-to", "x"}); err == nil {
		t.Fatal("migrate down-to x was accepted")
	}
}

func TestMigrateDownToErrors(t *testing.T) {
	dsn := useSQLite(t)
	st, err := sqlstore.OpenSQLite(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	t.Setenv(dbDSNEnv, dsn)
	err = (&MigrateDownToCmd{Version: 0}).Run(zerolog.Nop())
	if core.CodeOf(err) != core.Invalid {
		t.Fatalf("down-to 0: err = %v", err)
	}

	holdLeader(t, dsn)
	t.Setenv(dbDSNEnv, dsn)
	err = (&MigrateDownToCmd{Version: 1}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "stop it before migrate down-to") {
		t.Fatalf("down-to under a held lock: err = %v", err)
	}

	t.Setenv(dbDSNEnv, filepath.Join(t.TempDir(), "missing", "cardout.db"))
	if err := (&MigrateDownToCmd{Version: 1}).Run(zerolog.Nop()); err == nil || strings.Contains(err.Error(), "server holds") {
		t.Fatalf("down-to with an unlockable database: err = %v", err)
	}
}
