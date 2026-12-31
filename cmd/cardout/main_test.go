package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

func TestMain(m *testing.M) {
	drainTimeout = 0
	// A git hook and `git rebase --exec` set GIT_DIR, which would point the clone tests at the real repository.
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") {
			_ = os.Unsetenv(name)
		}
	}
	os.Exit(m.Run())
}

// useSQLite points the database settings at a fresh SQLite file and returns its path.
func useSQLite(t *testing.T) string {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cardout.db")
	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, dsn)
	return dsn
}

// holdLeader takes the leader lock of dsn until the test ends.
func holdLeader(t *testing.T, dsn string) {
	t.Helper()
	release, err := sqlstore.TryLeader(context.Background(), sqlstore.Config{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
}

// swapFile replaces *std with a temp file holding input for the test, and returns that file.
func swapFile(t *testing.T, std **os.File, input string) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "std")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	old := *std
	*std = f
	t.Cleanup(func() {
		*std = old
		f.Close()
	})
	return f
}

// pgSchema creates schema t_<rand> on the server CARDOUT_TEST_PG_DSN reaches, dropped when the
// test ends, and returns that DSN parsed, the schema's name and an admin connection; without
// the variable it skips the test.
func pgSchema(t *testing.T) (*url.URL, string, *sql.DB) {
	t.Helper()
	base := os.Getenv("CARDOUT_TEST_PG_DSN")
	if base == "" {
		t.Skip("CARDOUT_TEST_PG_DSN not set")
	}
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "t_" + hex.EncodeToString(b)
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Errorf("drop schema %s: %v", schema, err)
		}
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	return u, schema, admin
}
