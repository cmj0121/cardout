package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/migrations"
)

func TestMigrationKeepsPickLease(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	fsys, err := fs.Sub(migrations.FS, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Format(core.TimeLayout)
	if _, err := db.Exec("INSERT INTO repos (hash, name, next_id) VALUES (?, 'a', 2)", repoA); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO cards (key, repo, id, type, status, subject, rank, pick_at, pick_agent, created_at, updated_at) VALUES (?, ?, 1, 'task', 'processing', 'x', 0, ?, 'claude', ?, ?)",
		ka(1), repoA, at, at, at); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	card, err := s.GetCard(ctx, ka(1))
	if err != nil {
		t.Fatal(err)
	}
	if card.Pick == nil || card.Pick.At != at || card.Pick.Agent != "claude" {
		t.Fatalf("pick = %+v", card.Pick)
	}
}

func TestMigrationLegacyRepos(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	fsys, err := fs.Sub(migrations.FS, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO repos (hash, name, next_id) VALUES (?, 'old', 4)", repoA); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO repo_rules_log (repo, at, actor_kind, actor_name, new_rules) VALUES (?, 'x', 'agent', 'claude', '{}')", repoA); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	var source string
	if err := db.QueryRow("SELECT source FROM repo_rules_log").Scan(&source); err != nil || source != "agent" {
		t.Fatalf("log source = %q, %v", source, err)
	}
	if _, err := p.DownTo(ctx, 2); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	repos, err := s.ListRepos(ctx)
	want := []core.Repo{{Hash: repoA, Name: "old", NextID: 4, ReadStatus: core.ReadNoURL, TokenSource: core.TokenNone, Review: core.ReviewApproved}}
	if err != nil || !reflect.DeepEqual(repos, want) {
		t.Fatalf("ListRepos = %+v, %v; want %+v", repos, err, want)
	}
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, name, url) VALUES ('0000000A', 'x', 'https://h/a/b'), ('0000000B', 'y', 'https://h/a/b')")); err == nil {
		t.Fatal("duplicate url stored")
	}
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, name) VALUES ('0000000A', 'x'), ('0000000B', 'y')")); err != nil {
		t.Fatalf("two legacy repos: %v", err)
	}
}

func TestMigrationSessionOwnerEmail(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "cardout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fsys, err := fs.Sub(migrations.FS, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO github_accounts (login, name, avatar_url, token_ct, token_salt, token_nonce, updated_at) VALUES ('octo', '', '', x'00', x'00', x'00', 'x')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO sessions (id_hash, login, created_at, expires_at) VALUES ('h', 'octo', 'a', 'b')"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	var email string
	if err := db.QueryRow("SELECT owner_email FROM sessions").Scan(&email); err != nil || email != "" {
		t.Fatalf("old session owner_email = %q, %v; want empty", email, err)
	}
	if _, err := p.DownTo(ctx, 4); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.QueryRow("SELECT owner_email FROM sessions").Scan(&email); err == nil {
		t.Fatal("owner_email survived the down migration")
	}
}

// TestOpenWithoutMigrate: an Open that must not migrate refuses a fresh database, an older
// schema and a newer one, and leaves each as it found it; at the latest version it opens.
func TestOpenWithoutMigrate(t *testing.T) {
	ctx := context.Background()
	version := func(t *testing.T, cfg Config) (int64, error) {
		t.Helper()
		db, _, err := connect(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var v int64
		err = db.QueryRowContext(ctx, "SELECT MAX(version_id) FROM goose_db_version").Scan(&v)
		return v, err
	}

	fresh := testDB(t)
	if _, err := Open(ctx, fresh, WithoutMigrate()); core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "no CardOut schema") {
		t.Fatalf("fresh database: err = %v", err)
	}
	if fresh.Driver == "sqlite" {
		if _, err := os.Stat(fresh.DSN); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a refused open left a file at a missing path: %v", err)
		}
		if err := os.WriteFile(fresh.DSN, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(ctx, fresh, WithoutMigrate()); core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "no CardOut schema") {
			t.Fatalf("empty database file: err = %v", err)
		}
	}
	if _, err := version(t, fresh); err == nil {
		t.Fatal("a refused open created the version table")
	}

	cfg := testDB(t)
	s := openConfig(t, cfg)
	latest, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	src := s.migrations.ListSources()
	older := src[len(src)-2].Version
	if _, err := MigrateDownTo(ctx, cfg, older); err != nil {
		t.Fatal(err)
	}
	_, err = Open(ctx, cfg, WithoutMigrate())
	if core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), fmt.Sprintf("version %d", older)) || !strings.Contains(err.Error(), fmt.Sprint(latest)) {
		t.Fatalf("older schema: err = %v, want one naming %d and %d", err, older, latest)
	}
	if v, err := version(t, cfg); err != nil || v != older {
		t.Fatalf("schema after a refused open = %d, %v, want %d untouched", v, err, older)
	}

	s = openConfig(t, cfg)
	if _, err := s.db.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, true)"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(ctx, cfg, WithoutMigrate()); core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "newer") || !strings.Contains(err.Error(), "9999") {
		t.Fatalf("newer schema: err = %v", err)
	}
	if v, err := version(t, cfg); err != nil || v != 9999 {
		t.Fatalf("schema after a refused open = %d, %v, want 9999 untouched", v, err)
	}

	cur := testDB(t)
	openConfig(t, cur).Close()
	s = openConfig(t, cur, WithoutMigrate())
	if v, err := s.SchemaVersion(ctx); err != nil || v != latest {
		t.Fatalf("SchemaVersion without migrating = %d, %v, want %d", v, err, latest)
	}
	if _, err := s.ListRepos(ctx); err != nil {
		t.Fatalf("ListRepos without migrating: %v", err)
	}
}

// TestSchemaVersionOf: the schema version is read without migrating or creating anything, and a
// down-to that a failed blue/green switch runs keeps the rows written before it.
func TestSchemaVersionOf(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	if v, err := SchemaVersionOf(ctx, cfg); err != nil || v != 0 {
		t.Fatalf("no database: %d, %v, want 0", v, err)
	}
	if cfg.Driver == "sqlite" {
		if _, err := os.Stat(cfg.DSN); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("reading the version created %s: %v", cfg.DSN, err)
		}
	}

	s := openConfig(t, cfg)
	repo, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://example.invalid/rollback/kept", Name: "kept"})
	if err != nil {
		t.Fatal(err)
	}
	latest, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	src := s.migrations.ListSources()
	s.Close()
	if v, err := SchemaVersionOf(ctx, cfg); err != nil || v != latest {
		t.Fatalf("migrated database: %d, %v, want %d", v, err, latest)
	}

	older := src[len(src)-2].Version
	if _, err := MigrateDownTo(ctx, cfg, older); err != nil {
		t.Fatal(err)
	}
	if v, err := SchemaVersionOf(ctx, cfg); err != nil || v != older {
		t.Fatalf("after down-to: %d, %v, want %d", v, err, older)
	}
	s = openConfig(t, cfg)
	if _, err := s.RepoWorkspace(ctx, repo.Hash); err != nil {
		t.Fatalf("the repository written before the down-to is gone: %v", err)
	}
}

// A table rebuild that leaves a row pointing at nothing fails and is rolled back whole.
func TestWithoutForeignKeysChecksAfterwards(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	db, err := openSQLiteDB(filepath.Join(t.TempDir(), "fk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		"CREATE TABLE parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE child (id INTEGER PRIMARY KEY, parent INTEGER NOT NULL REFERENCES parent(id))",
		"INSERT INTO parent (id) VALUES (1)",
		"INSERT INTO child (id, parent) VALUES (10, 1)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	err = withoutForeignKeys(ctx, db, []string{"INSERT INTO child (id, parent) VALUES (11, 1)", "DELETE FROM parent"})
	if want := "foreign key check: child row 10 references a missing parent"; err == nil || err.Error() != want {
		t.Fatalf("a rebuild that orphans a row = %v, want %q", err, want)
	}
	if err := withoutForeignKeys(ctx, db, []string{"INSERT INTO child (id, parent) VALUES (11, 1)", "not sql"}); err == nil {
		t.Fatal("a rebuild with a bad step succeeded")
	}
	if got := dumpRows(t, db, "SELECT (SELECT count(*) FROM parent), (SELECT count(*) FROM child)"); got[0] != "[1 1]" {
		t.Fatalf("rows after the failed rebuilds = %v, want them rolled back", got)
	}
	// foreign keys are enforced again on the connection the rebuild used
	if _, err := db.Exec("INSERT INTO child (id, parent) VALUES (12, 99)"); err == nil {
		t.Fatal("foreign keys stayed off after the rebuild")
	}
	if err := withoutForeignKeys(ctx, db, []string{"DELETE FROM child", "DELETE FROM parent"}); err != nil {
		t.Fatalf("a clean rebuild: %v", err)
	}
}
