package store

import (
	"context"
	"database/sql"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

// migrationProvider opens a fresh database on the current backend with a goose provider over
// the store's migrations, migrated to nothing yet.
func migrationProvider(t *testing.T) (*sql.DB, *goose.Provider) {
	t.Helper()
	cfg := testDB(t)
	var (
		db   *sql.DB
		err  error
		opts []goose.ProviderOption
	)
	dialect := goose.DialectSQLite3
	if backend == "postgres" {
		dialect = goose.DialectPostgres
		db, err = sql.Open("pgx", cfg.DSN)
	} else {
		db, err = openSQLiteDB(cfg.DSN)
		opts = append(opts, goose.WithGoMigrations(sqliteMigrations()...))
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	fsys, err := fs.Sub(migrations, "migrations/"+backend)
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(dialect, db, fsys, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return db, p
}

// TestMigrationWorkspaces runs migration 15 up and down, on the current backend: every repo
// joins the default workspace, and the down migration keeps the repos and their URLs unique.
func TestMigrationWorkspaces(t *testing.T) {
	ctx := context.Background()
	db, p := migrationProvider(t)
	if _, err := p.UpTo(ctx, 14); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO repos (hash, name, next_id, url) VALUES ('" + repoA + "', 'a', 3, 'https://h/o/a')",
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoB + "', 'legacy', 1)",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at) VALUES ('CO-" + repoA + "-1', '" + repoA + "', 1, 'task', 'initial', 'x', 1, 't', 't')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := p.UpTo(ctx, 15); err != nil {
		t.Fatalf("up: %v", err)
	}
	if got := dumpRows(t, db, "SELECT id, slug, name, plan, state FROM workspaces"); !slices.Equal(got, []string{"[1 default Default unlimited ok]"}) {
		t.Fatalf("workspaces = %v", got)
	}
	got := dumpRows(t, db, "SELECT r.hash, w.slug FROM repos r JOIN workspaces w ON w.id = r.workspace_id ORDER BY r.hash")
	if want := []string{"[" + repoA + " default]", "[" + repoB + " default]"}; !slices.Equal(got, want) {
		t.Fatalf("repo workspaces = %v, want %v", got, want)
	}
	if _, err := db.Exec("INSERT INTO repos (hash, name, workspace_id) VALUES ('0000000F', 'x', 99)"); err == nil {
		t.Fatal("a repo joined a missing workspace")
	}
	if _, err := db.Exec("INSERT INTO workspaces (slug, name, created_at) VALUES ('second', 'Second', 't')"); err != nil {
		t.Fatalf("second workspace: %v", err)
	}
	if got := dumpRows(t, db, "SELECT id FROM workspaces WHERE slug = 'second'"); !slices.Equal(got, []string{"[2]"}) {
		t.Fatalf("second workspace id = %v", got)
	}
	if _, err := db.Exec("DELETE FROM workspaces WHERE slug = 'second'"); err != nil {
		t.Fatal(err)
	}

	if _, err := p.DownTo(ctx, 14); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := db.Exec("SELECT workspace_id FROM repos"); err == nil {
		t.Fatal("workspace_id survived the down migration")
	}
	if _, err := db.Exec("SELECT 1 FROM workspaces"); err == nil {
		t.Fatal("workspaces survived the down migration")
	}
	got = dumpRows(t, db, "SELECT r.hash, r.next_id, r.url, c.key FROM repos r LEFT JOIN cards c ON c.repo = r.hash ORDER BY r.hash")
	if want := []string{"[" + repoA + " 3 https://h/o/a CO-" + repoA + "-1]", "[" + repoB + " 1 <nil> <nil>]"}; !slices.Equal(got, want) {
		t.Fatalf("repos after down = %v, want %v", got, want)
	}
	_, err := db.Exec("INSERT INTO repos (hash, name, url) VALUES ('0000000C', 'c', 'https://h/o/a')")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unique") {
		t.Fatalf("duplicate url after down = %v, want a unique violation", err)
	}
	if _, err := p.UpTo(ctx, 15); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// addWorkspace adds a workspace by hand, as the workspace API does not exist yet.
func addWorkspace(t *testing.T, s *SQL, slug string) int64 {
	t.Helper()
	if _, err := s.db.Exec(s.q("INSERT INTO workspaces (slug, name, created_at) VALUES (?, ?, 't')"), slug, slug); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := s.db.QueryRow(s.q("SELECT id FROM workspaces WHERE slug = ?"), slug).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func repoWorkspace(t *testing.T, s *SQL, hash string) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow(s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestCreateRepoURLPerWorkspace: a URL is unique within a workspace, not across them.
func TestCreateRepoURLPerWorkspace(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	const url = "https://github.com/cmj0121/cardout"
	first, err := s.CreateRepo(ctx, NewRepo{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	if ws := repoWorkspace(t, s, first.Hash); ws != DefaultWorkspace {
		t.Fatalf("workspace = %d, want the default", ws)
	}
	_, err = s.CreateRepo(ctx, NewRepo{URL: url, Workspace: DefaultWorkspace})
	wantCode(t, err, Conflict)
	if want := "repository " + url + " already exists as " + first.Hash; err.Error() != want {
		t.Fatalf("err = %q, want %q", err, want)
	}

	other := addWorkspace(t, s, "other")
	second, err := s.CreateRepo(ctx, NewRepo{URL: url, Workspace: other})
	if err != nil {
		t.Fatalf("same URL in another workspace: %v", err)
	}
	if second.Hash == first.Hash {
		t.Fatalf("both workspaces got hash %s", first.Hash)
	}
	if ws := repoWorkspace(t, s, second.Hash); ws != other {
		t.Fatalf("workspace = %d, want %d", ws, other)
	}
	_, err = s.CreateRepo(ctx, NewRepo{URL: url, Workspace: other})
	wantCode(t, err, Conflict)
	if !strings.HasSuffix(err.Error(), " "+second.Hash) {
		t.Fatalf("err = %q, want the other workspace's hash %s", err, second.Hash)
	}
	if _, err := s.CreateRepo(ctx, NewRepo{URL: "https://github.com/a/b", Workspace: 99}); err == nil {
		t.Fatal("created a repo in a missing workspace")
	}
}

// TestUpdateRepoURLPerWorkspace: a legacy repo claims its URL within its own workspace.
func TestUpdateRepoURLPerWorkspace(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	const url = "https://github.com/cmj0121/cardout"
	taken := addRepo(t, s, repoA, "a")
	other := addWorkspace(t, s, "other")
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, workspace_id, name) VALUES (?, ?, 'legacy'), (?, ?, 'legacy')"),
		repoB, other, "0000000C", DefaultWorkspace); err != nil {
		t.Fatal(err)
	}
	_, err := s.UpdateRepo(ctx, "0000000C", RepoPatch{SetURL: true, URL: *taken.URL})
	wantCode(t, err, Conflict)
	if _, err := s.UpdateRepo(ctx, repoB, RepoPatch{SetURL: true, URL: *taken.URL}); err != nil {
		t.Fatalf("taken URL in another workspace: %v", err)
	}
	if _, err := s.UpdateRepo(ctx, "0000000C", RepoPatch{SetURL: true, URL: url}); err != nil {
		t.Fatal(err)
	}
}

// TestImportURLClashesOnlyInDefault: an imported repo joins the default workspace, so a URL
// another workspace uses does not clash.
func TestImportURLClashesOnlyInDefault(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	other := addWorkspace(t, s, "other")
	url := testURL("00ABCDEF")
	if _, err := s.CreateRepo(ctx, NewRepo{URL: url, Workspace: other}); err != nil {
		t.Fatal(err)
	}
	at := "2026-06-01T00:00:00.000Z"
	b := BoardFile{
		Format: BoardFormat, Version: BoardVersion, ExportedAt: at,
		Repositories: []BoardRepo{{Hash: "00ABCDEF", Name: "x", NextID: 1, URL: &url, ReadStatus: ReadUnknown}},
	}
	if _, err := s.ImportBoard(ctx, b, OnConflictRefuse); err != nil {
		t.Fatalf("import: %v", err)
	}
	if ws := repoWorkspace(t, s, "00ABCDEF"); ws != DefaultWorkspace {
		t.Fatalf("imported workspace = %d, want the default", ws)
	}
}
