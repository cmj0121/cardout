package sqlstore

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func TestReopenKeepsPragmas(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	var fk int
	if err := again.db.QueryRow(again.q("PRAGMA foreign_keys")).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
	var mode string
	if err := again.db.QueryRow(again.q("PRAGMA journal_mode")).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %s, %v", mode, err)
	}
}

func TestOpenEscapesPath(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "a?b#c%25d e")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "card?out#.db")
	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	addRepo(t, s, repoA, "a")
	var fk int
	if err := s.db.QueryRow(s.q("PRAGMA foreign_keys")).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("db not at the literal path: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(dir))
	if len(entries) != 1 {
		t.Fatalf("stray files next to dir: %v", entries)
	}
}

func TestOpenCreatesPrivateFiles(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	addRepo(t, s, repoA, "a")
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("%s mode = %o, want 600", filepath.Base(p), mode)
		}
	}
}

func TestOpenKeepsExistingFileMode(t *testing.T) {
	sqliteOnly(t)
	path := filepath.Join(t.TempDir(), "cardout.db")
	if err := os.WriteFile(path, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	s, err := OpenSQLite(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o640 {
		t.Fatalf("mode = %o, want 640", mode)
	}
}

func TestPostgresSchemaOnEveryConnection(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	s := open(t)
	ctx := context.Background()
	var want string
	if err := s.db.QueryRow("SELECT current_schema()").Scan(&want); err != nil || len(want) < 3 || want[:2] != "t_" {
		t.Fatalf("current_schema = %q, %v", want, err)
	}
	conns := make([]*sql.Conn, 5)
	for i := range conns {
		c, err := s.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns[i] = c
	}
	for i, c := range conns {
		var got string
		if err := c.QueryRowContext(ctx, "SELECT current_schema()").Scan(&got); err != nil || got != want {
			t.Fatalf("conn %d current_schema = %q, %v; want %q", i, got, err, want)
		}
	}
}

func TestReopenKeepsData(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg)
	addRepo(t, s, repoA, "a")
	mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "x"})
	want, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	again := openConfig(t, cfg)
	if v, err := again.SchemaVersion(ctx); err != nil || v != want {
		t.Fatalf("SchemaVersion after reopen = %d, %v; want %d", v, err, want)
	}
	if card, err := again.GetCard(ctx, ka(1)); err != nil || card.Subject != "x" {
		t.Fatalf("card = %+v, %v", card, err)
	}
	if err := again.Ready(ctx); err != nil {
		t.Fatalf("Ready after reopen = %v", err)
	}
}

func TestPGConfigConnectTimeout(t *testing.T) {
	for dsn, want := range map[string]time.Duration{
		"postgres://u@db.invalid/cardout":                   defaultConnectTimeout,
		"postgres://u@db.invalid/cardout?connect_timeout=3": 3 * time.Second,
		"host=db.invalid user=u connect_timeout=25":         25 * time.Second,
	} {
		pc, err := pgConfig(dsn)
		if err != nil {
			t.Fatalf("pgConfig(%q): %v", dsn, err)
		}
		if pc.ConnectTimeout != want {
			t.Errorf("pgConfig(%q).ConnectTimeout = %v, want %v", dsn, pc.ConnectTimeout, want)
		}
	}
}

// refusedPG is a PostgreSQL DSN nothing listens on, so a connection is refused at once.
const refusedPG = "postgres://cardout:s3cret-pw@127.0.0.1:1/cardout?connect_timeout=2&sslmode=disable"

func TestOpenRefusesBadConfig(t *testing.T) {
	ctx := context.Background()
	for say, tc := range map[string]struct {
		cfg  Config
		want string
	}{
		"unknown driver":  {Config{Driver: "mysql", DSN: "x"}, `unknown database driver "mysql"`},
		"no driver":       {Config{DSN: filepath.Join(t.TempDir(), "cardout.db")}, `unknown database driver ""`},
		"bad postgres":    {Config{Driver: "postgres", DSN: "postgres://%zz"}, "open postgres: "},
		"missing folder":  {Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "none", "cardout.db")}, "create "},
		"postgres is off": {Config{Driver: "postgres", DSN: refusedPG}, "migrate postgres database: "},
	} {
		s, err := Open(ctx, tc.cfg)
		if err == nil {
			s.Close()
			t.Errorf("%s: Open succeeded", say)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Open = %v, want an error with %q", say, err, tc.want)
		}
		if strings.Contains(err.Error(), "s3cret-pw") {
			t.Errorf("%s: the error shows the DSN's password: %v", say, err)
		}
		if _, verr := SchemaVersionOf(ctx, tc.cfg); verr == nil && tc.cfg.Driver != "sqlite" {
			t.Errorf("%s: SchemaVersionOf succeeded", say)
		}
		if _, derr := MigrateDownTo(ctx, tc.cfg, 1); derr == nil {
			t.Errorf("%s: MigrateDownTo succeeded", say)
		}
	}
}
